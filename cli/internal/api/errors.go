package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// Error is a non-2xx answer of the API: the fixed type/code vocabulary of the API reference.
type Error struct {
	Status     int           `json:"status"`
	Type       string        `json:"type"`
	Code       string        `json:"code"`
	Message    string        `json:"message"`
	Param      string        `json:"param,omitempty"`
	RequestID  string        `json:"request_id,omitempty"`
	Details    *ErrorDetails `json:"details,omitempty"`
	RetryAfter time.Duration `json:"-"`
	// Cost is what the failed request was charged ("0.0001"), from X-Cost or, for a stream, from
	// the usage reported before its error event; "" when the API sent none (nothing charged). Only a
	// stream that failed after delivering output is charged, and its Idempotency-Key then replays
	// the same error with X-Cost for the key's lifetime.
	Cost string `json:"-"`
}

// ErrorDetails is sent with concurrency_limit_exceeded and queue_full (the refusing pool), with
// spend_limit_exceeded (the refusing limit) and with model_retired (when, and what replaces it). It re-encodes exactly as the API sent it, so --json
// error output never invents a zero or drops a field.
type ErrorDetails struct {
	// Limit and InUse: the refusing pool's limit and slots in use (the API key's own limit when that
	// refused).
	Limit *int `json:"limit,omitempty"`
	InUse *int `json:"in_use,omitempty"`
	// Category of the refusing pool ("" when the key's own limit refused); Model is the model whose
	// own pool refused, nil for a category pool.
	Category string  `json:"category,omitempty"`
	Model    *string `json:"model,omitempty"`
	// queue_full: tasks waiting in the pool and the most it may hold.
	Queued     *int `json:"queued,omitempty"`
	QueueLimit *int `json:"queue_limit,omitempty"`
	// spend_limit_exceeded.
	Scope      string `json:"scope,omitempty"`
	SpendLimit string `json:"spend_limit,omitempty"`
	Remaining  string `json:"remaining,omitempty"`
	ResetsAt   int64  `json:"resets_at,omitempty"`
	// model_retired: when the model was retired (Unix seconds) and the model to use instead, nil
	// when none is named or it is no longer on sale.
	RetiredAt   int64   `json:"retired_at,omitempty"`
	Replacement *string `json:"replacement,omitempty"`

	raw json.RawMessage
}

// UnmarshalJSON keeps the object as received.
func (d *ErrorDetails) UnmarshalJSON(b []byte) error {
	type plain ErrorDetails
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*d = ErrorDetails(p)
	d.raw = append(json.RawMessage(nil), b...)
	return nil
}

// MarshalJSON writes the object as received (or the fields, for one built in code).
func (d ErrorDetails) MarshalJSON() ([]byte, error) {
	if d.raw != nil {
		return d.raw, nil
	}
	type plain ErrorDetails
	return json.Marshal(plain(d))
}

// Pool names the refusing pool for people: the model, or the category with " models".
func (d *ErrorDetails) Pool() string {
	switch {
	case d == nil:
		return ""
	case d.Model != nil && *d.Model != "":
		return *d.Model
	case d.Category != "":
		return d.Category + " models"
	}
	return ""
}

// codeInProgress is the 409 of a request whose first attempt, under the same Idempotency-Key, is
// still running.
const codeInProgress = "request_in_progress"

// InProgress reports that the first attempt under the same Idempotency-Key is still running.
func (e *Error) InProgress() bool { return e.Code == codeInProgress }

// ZeroLimit reports a concurrency_limit_exceeded whose limit is 0: waiting does not clear it.
func (e *Error) ZeroLimit() bool {
	return e.Code == "concurrency_limit_exceeded" && e.Details != nil && e.Details.Limit != nil && *e.Details.Limit == 0
}

// Int dereferences an optional count (0 when absent).
func Int(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func (e *Error) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.Status)
	}
	if e.Code != "" {
		return fmt.Sprintf("%s (%s)", msg, e.Code)
	}
	return msg
}

// TaskError is the error stored on a failed task (same vocabulary, no request id).
type TaskError struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Param   string `json:"param,omitempty"`
}

// decodeError builds an *Error from a response; bodies that are not the documented envelope
// (a proxy page, an empty body) still yield a typed error derived from the status code.
func decodeError(resp *http.Response, body []byte) *Error {
	var env struct {
		Error *Error `json:"error"`
	}
	e := &Error{}
	if json.Unmarshal(body, &env) == nil && env.Error != nil {
		e = env.Error
	}
	e.Status = resp.StatusCode
	if e.RequestID == "" {
		e.RequestID = resp.Header.Get("X-Request-Id")
	}
	if e.Type == "" {
		e.Type = typeForStatus(resp.StatusCode)
	}
	if e.Message == "" {
		e.Message = http.StatusText(resp.StatusCode)
	}
	e.Cost = resp.Header.Get("X-Cost")
	if ra := resp.Header.Get("Retry-After"); ra != "" {
		if s, err := strconv.Atoi(ra); err == nil && s >= 0 {
			e.RetryAfter = time.Duration(s) * time.Second
		}
	}
	return e
}

func typeForStatus(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return "authentication_error"
	case status == http.StatusPaymentRequired:
		return "billing_error"
	case status == http.StatusForbidden:
		return "permission_error"
	case status == http.StatusNotFound:
		return "not_found_error"
	case status == http.StatusConflict:
		return "conflict_error"
	case status == http.StatusTooManyRequests:
		return "rate_limit_error"
	case status >= 400 && status < 500:
		return "invalid_request_error"
	default:
		return "api_error"
	}
}
