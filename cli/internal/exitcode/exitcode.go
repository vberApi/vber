// Package exitcode maps failures to stable process exit codes, so scripts and agents can branch on
// the kind of failure without parsing text. The table is part of the CLI's public contract
// (the CLI guide, vber.ai/developers/cli); never renumber an existing code.
package exitcode

// Exit codes.
const (
	OK             = 0
	Failure        = 1   // unexpected error
	Usage          = 2   // invalid command, flag, argument or input file
	Auth           = 3   // no key, or the key is invalid / revoked
	Permission     = 4   // account suspended, IP not allowed, key scope
	NotFound       = 5   // model or resource does not exist, or the model was retired
	Billing        = 6   // insufficient balance, spend limit, estimate above max_cost_estimate, account restricted
	RateLimit      = 7   // concurrency or request-rate limit, or a full task queue
	InvalidRequest = 8   // the API rejected the request parameters or input media
	Content        = 9   // content rejected by policy
	Conflict       = 10  // idempotency conflict / request in progress / task can no longer be canceled
	Server         = 11  // generation failed, service unavailable, internal error, timeout
	Network        = 12  // the API could not be reached
	Canceled       = 13  // the task was canceled
	WaitTimeout    = 14  // the task is still queued or running when --timeout elapsed
	Signature      = 15  // webhook signature invalid
	Interrupted    = 130 // Ctrl-C, or the run was not confirmed at the prompt
)

// ForErrorType maps the public error type vocabulary.
func ForErrorType(t string) int {
	switch t {
	case "authentication_error":
		return Auth
	case "permission_error":
		return Permission
	case "not_found_error":
		return NotFound
	case "billing_error":
		return Billing
	case "rate_limit_error":
		return RateLimit
	case "invalid_request_error":
		return InvalidRequest
	case "content_error":
		return Content
	case "conflict_error":
		return Conflict
	case "api_error":
		return Server
	}
	return Failure
}

// Entry is one row of the table. Its JSON form ({"code","name","meaning"}) is what
// `vber exit-codes --json` prints: a public machine contract (vber.ai/developers/cli), so the keys never change.
type Entry struct {
	Code    int    `json:"code"`
	Name    string `json:"name"`
	Meaning string `json:"meaning"`
}

// Table lists every code with its meaning (rendered by `vber exit-codes`).
var Table = []Entry{
	{OK, "ok", "success"},
	{Failure, "failure", "unexpected error"},
	{Usage, "usage", "invalid command, flag, argument or input file"},
	{Auth, "auth", "not logged in, or the API key is invalid or revoked"},
	{Permission, "permission", "account suspended, IP not allowed or key scope too narrow"},
	{NotFound, "not_found", "the model or resource does not exist, or the model was retired"},
	{Billing, "billing", "insufficient balance, spend limit reached, estimate above --max-cost-estimate or account restricted"},
	{RateLimit, "rate_limit", "concurrency or request-rate limit reached, or the task queue is full (retry later)"},
	{InvalidRequest, "invalid_request", "the API rejected the parameters or the input media"},
	{Content, "content", "the content was rejected by policy"},
	{Conflict, "conflict", "idempotency conflict, the same request is still running, or the task has started or finished and can no longer be canceled"},
	{Server, "server", "generation failed, service unavailable or timed out"},
	{Network, "network", "the API could not be reached"},
	{Canceled, "canceled", "the task was canceled"},
	{WaitTimeout, "wait_timeout", "the task was still queued or running when --timeout elapsed"},
	{Signature, "signature", "the webhook signature is invalid"},
	{Interrupted, "interrupted", "interrupted (Ctrl-C) or not confirmed at the prompt"},
}
