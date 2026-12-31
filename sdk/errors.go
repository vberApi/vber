package vber

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Error classes of the platform error table. An *APIError matches its class and the classes above
// it with errors.Is, e.g. errors.Is(err, ErrContentRejected) and errors.Is(err, ErrUnprocessable).
var (
	ErrBadRequest              = errors.New("vber: bad request")                // 400 invalid_request_error
	ErrAuthentication          = errors.New("vber: authentication failed")      // 401
	ErrBilling                 = errors.New("vber: billing error")              // 402
	ErrMaxCostEstimateExceeded = errors.New("vber: max cost estimate exceeded") // 402 max_cost_estimate_exceeded (the estimate is above the limit; nothing ran or was charged)
	ErrPermissionDenied        = errors.New("vber: permission denied")          // 403
	ErrNotFound                = errors.New("vber: not found")                  // 404
	ErrModelRetired            = errors.New("vber: model retired")              // 404 model_retired (retired in the last 90 days; never retried)
	ErrConflict                = errors.New("vber: conflict")                   // 409 conflict_error
	ErrTaskNotCancellable      = errors.New("vber: task not cancellable")       // 409 task_not_cancellable (started or finished; never retried)
	ErrUnprocessable           = errors.New("vber: unprocessable request")      // 422
	ErrIdempotencyKeyReused    = errors.New("vber: idempotency key reused")     // 422 idempotency_key_reused
	ErrContentRejected         = errors.New("vber: content rejected")           // 422 content_rejected
	ErrInputUnprocessable      = errors.New("vber: input unprocessable")        // 422 input_unprocessable
	ErrRateLimit               = errors.New("vber: rate limited")               // 429
	ErrQueueFull               = errors.New("vber: queue full")                 // 429 queue_full (nothing created or charged)
	ErrServer                  = errors.New("vber: server error")               // 5xx
	ErrInternal                = errors.New("vber: internal error")             // 500
	ErrGenerationFailed        = errors.New("vber: generation failed")          // 502
	ErrServiceUnavailable      = errors.New("vber: service unavailable")        // 503
	ErrGatewayTimeout          = errors.New("vber: gateway timeout")            // 504

	// ErrConnection: the request produced no complete response (DNS, TLS, reset, a body cut off).
	// ErrTimeout is a subclass.
	ErrConnection = errors.New("vber: connection error")
	ErrTimeout    = errors.New("vber: request timed out")
	// ErrFileRejected: an uploaded file failed validation.
	ErrFileRejected = errors.New("vber: file rejected")
	// ErrWebhookVerification: a webhook signature is missing, malformed, stale or wrong.
	ErrWebhookVerification = errors.New("vber: webhook verification failed")
)

// APIError is an error answered by the API.
type APIError struct {
	// Status is the HTTP status; 0 for an error event inside a stream.
	Status    int
	Type      string
	Code      string
	Message   string
	Param     string
	RequestID string
	// RetryAfter from the Retry-After header (429, 503); 0 when absent.
	RetryAfter time.Duration
	// Details is set for concurrency_limit_exceeded, queue_full, spend_limit_exceeded and
	// model_retired.
	Details *ErrorDetails
	// TaskID is the task Tasks.Wait or Tasks.Run was waiting for; "" on every other error.
	TaskID string
	// IdempotencyKey the failed request was sent under, on every error of a POST: repeat the same
	// call WithIdempotencyKey(it) and nothing runs or is charged twice.
	IdempotencyKey string
	Header         http.Header
	Body           []byte
	class          error
	// unreadable: a successful answer that cannot be read, or that ended early. The request ran.
	unreadable bool
}

// ErrorDetails accompanies concurrency_limit_exceeded and queue_full (the refusing pool),
// spend_limit_exceeded (the refusing spend limit) and model_retired (when, and what replaces it).
type ErrorDetails struct {
	// Limit is the concurrency limit of the pool that refused (the API key's own limit when that
	// refused); InUse its slots in use.
	Limit int `json:"limit"`
	InUse int `json:"in_use"`
	// Category of the refusing pool; "" when the API key's own limit refused.
	Category string `json:"category,omitempty"`
	// Model whose own pool refused; nil when the category's pool did (or the key's limit).
	Model *string `json:"model,omitempty"`
	// Queued and QueueLimit: tasks waiting in that pool and the most it may hold (queue_full).
	Queued     int `json:"queued,omitempty"`
	QueueLimit int `json:"queue_limit,omitempty"`
	// spend_limit_exceeded: the limit that refused, its amount, what is left and when it resets.
	Scope      string `json:"scope,omitempty"`
	SpendLimit Money  `json:"spend_limit,omitempty"`
	Remaining  Money  `json:"remaining,omitempty"`
	ResetsAt   int64  `json:"resets_at,omitempty"`
	// model_retired: when the model was retired (Unix seconds) and the model to use instead;
	// Replacement is empty when none is named or it is no longer on sale.
	RetiredAt   int64  `json:"retired_at,omitempty"`
	Replacement string `json:"replacement,omitempty"`
}

func (e *APIError) Error() string {
	var b strings.Builder
	b.WriteString("vber: ")
	if e.Status != 0 {
		b.WriteString(strconv.Itoa(e.Status) + " ")
	}
	if e.Code != "" {
		b.WriteString(e.Code + ": ")
	}
	b.WriteString(e.Message)
	if e.RequestID != "" {
		b.WriteString(" (request " + e.RequestID + ")")
	}
	if e.unreadable || e.Code == codeInProgress {
		b.WriteString(keySuffix(e.IdempotencyKey))
	}
	b.WriteString(taskSuffix(e.TaskID))
	return b.String()
}

// keySuffix names the key of a request whose result is not known.
func keySuffix(key string) string {
	if key == "" {
		return ""
	}
	return " (Idempotency-Key " + key + ")"
}

func taskSuffix(id string) string {
	if id == "" {
		return ""
	}
	return " (task " + id + ")"
}

// Is reports whether target is the error's class or one of its parent classes.
func (e *APIError) Is(target error) bool {
	for c := e.class; c != nil; c = parentClass[c] {
		if c == target {
			return true
		}
	}
	return false
}

var parentClass = map[error]error{
	ErrModelRetired:            ErrNotFound,
	ErrMaxCostEstimateExceeded: ErrBilling,
	ErrTaskNotCancellable:      ErrConflict,
	ErrQueueFull:               ErrRateLimit,
	ErrIdempotencyKeyReused:    ErrUnprocessable,
	ErrContentRejected:         ErrUnprocessable,
	ErrInputUnprocessable:      ErrUnprocessable,
	ErrInternal:                ErrServer,
	ErrGenerationFailed:        ErrServer,
	ErrServiceUnavailable:      ErrServer,
	ErrGatewayTimeout:          ErrServer,
}

var classByCode = map[string]error{
	"invalid_parameter":          ErrBadRequest,
	"missing_parameter":          ErrBadRequest,
	"unsupported_parameter":      ErrBadRequest,
	"invalid_json":               ErrBadRequest,
	"invalid_api_key":            ErrAuthentication,
	"revoked_api_key":            ErrAuthentication,
	"insufficient_balance":       ErrBilling,
	"spend_limit_exceeded":       ErrBilling,
	"max_cost_estimate_exceeded": ErrMaxCostEstimateExceeded,
	"account_restricted":         ErrBilling,
	"account_suspended":          ErrPermissionDenied,
	"ip_not_allowed":             ErrPermissionDenied,
	"scope_not_allowed":          ErrPermissionDenied,
	"model_not_found":            ErrNotFound,
	"model_retired":              ErrModelRetired,
	"resource_not_found":         ErrNotFound,
	codeInProgress:               ErrConflict,
	"task_not_cancellable":       ErrTaskNotCancellable,
	"idempotency_key_reused":     ErrIdempotencyKeyReused,
	"content_rejected":           ErrContentRejected,
	"input_unprocessable":        ErrInputUnprocessable,
	"concurrency_limit_exceeded": ErrRateLimit,
	"rate_limit_exceeded":        ErrRateLimit,
	"rejection_rate_exceeded":    ErrRateLimit,
	"queue_full":                 ErrQueueFull,
	// Only ever the error code of a task that waited too long in the queue, never an HTTP error.
	"queue_timeout":       ErrRateLimit,
	"internal_error":      ErrInternal,
	"generation_failed":   ErrGenerationFailed,
	"service_unavailable": ErrServiceUnavailable,
	"timeout":             ErrGatewayTimeout,
}

var classByStatus = map[int]error{
	400: ErrBadRequest,
	401: ErrAuthentication,
	402: ErrBilling,
	403: ErrPermissionDenied,
	404: ErrNotFound,
	409: ErrConflict,
	422: ErrUnprocessable,
	429: ErrRateLimit,
	500: ErrInternal,
	502: ErrGenerationFailed,
	503: ErrServiceUnavailable,
	504: ErrGatewayTimeout,
}

// ConnectionError wraps a transport failure; it matches ErrConnection (and ErrTimeout for timeouts).
// The SDK's own timeout also matches context.DeadlineExceeded, never context.Canceled.
type ConnectionError struct {
	Timeout bool
	Err     error
	// TaskID is the task Tasks.Wait or Tasks.Run was waiting for; "" on every other error.
	TaskID string
	// IdempotencyKey the request was sent under, for a POST. It may have run all the same: repeat the
	// same call WithIdempotencyKey(it) to get its result without running or paying twice.
	IdempotencyKey string
}

func (e *ConnectionError) Error() string {
	if e.Timeout {
		return "vber: request timed out: " + e.Err.Error() + keySuffix(e.IdempotencyKey) + taskSuffix(e.TaskID)
	}
	return "vber: connection error: " + e.Err.Error() + keySuffix(e.IdempotencyKey) + taskSuffix(e.TaskID)
}

func (e *ConnectionError) Unwrap() error { return e.Err }

func (e *ConnectionError) Is(target error) bool {
	return target == ErrConnection || (e.Timeout && target == ErrTimeout)
}

// WaitTimeoutError: Tasks.Wait / Tasks.Run gave up before the task was terminal. The task carries
// on (running, or waiting in its queue); Task is the last state seen. A queued task can still be
// canceled free of charge. When no poll was answered at all, Task has only its ID.
type WaitTimeoutError struct {
	Task   *Task
	TaskID string
}

func (e *WaitTimeoutError) Error() string {
	if e.Task.Status == "" {
		return fmt.Sprintf("vber: the status of task %s could not be read before the wait timeout", e.Task.ID)
	}
	where := string(e.Task.Status)
	if e.Task.Status == TaskQueued && e.Task.QueuePosition != nil {
		where = fmt.Sprintf("queued (position %d)", *e.Task.QueuePosition)
	}
	return fmt.Sprintf("vber: task %s is still %s after the wait timeout", e.Task.ID, where)
}

// TaskFailedError: Tasks.Run ended failed or canceled; any charge is on Task.Cost. Code is the
// task's error code, e.g. "queue_timeout" for a task that never started (not charged).
type TaskFailedError struct {
	Task   *Task
	TaskID string
}

func (e *TaskFailedError) Error() string {
	if e.Task.Error != nil {
		return fmt.Sprintf("vber: task %s %s: %s: %s", e.Task.ID, e.Task.Status, e.Task.Error.Code, e.Task.Error.Message)
	}
	return fmt.Sprintf("vber: task %s %s", e.Task.ID, e.Task.Status)
}

// Code of the task error ("" when none).
func (e *TaskFailedError) Code() string {
	if e.Task.Error == nil {
		return ""
	}
	return e.Task.Error.Code
}

// WaitCanceledError: the context ended while Tasks.Wait or Tasks.Run was waiting. It wraps the
// context's error (errors.Is with context.Canceled or context.DeadlineExceeded); the task carries on.
type WaitCanceledError struct {
	TaskID string
	Err    error
}

func (e *WaitCanceledError) Error() string {
	return "vber: stopped waiting for task " + e.TaskID + ": " + e.Err.Error()
}

func (e *WaitCanceledError) Unwrap() error { return e.Err }

// withTaskID names the task being waited for in the error that ended the wait.
func withTaskID(err error, id string) error {
	var api *APIError
	var conn *ConnectionError
	switch {
	case errors.As(err, &api):
		api.TaskID = id
	case errors.As(err, &conn):
		conn.TaskID = id
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return &WaitCanceledError{TaskID: id, Err: err}
	}
	return err
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if s, err := strconv.ParseFloat(v, 64); err == nil {
		if s < 0 {
			return 0
		}
		return time.Duration(s * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
