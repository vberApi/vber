package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/build"
	"go.vber.ai/cli/internal/exitcode"
	"go.vber.ai/cli/internal/ui"
)

// usageError is a mistake in the command line or its input files.
type usageError struct {
	msg  string
	hint string
}

func (e *usageError) Error() string { return e.msg }

func usageErr(msg string) error { return &usageError{msg: msg} }

func usageErrf(format string, args ...any) error {
	return &usageError{msg: fmt.Sprintf(format, args...)}
}

func usageHint(msg, hint string) error { return &usageError{msg: msg, hint: hint} }

type notLoggedInError struct{ profile string }

func (e *notLoggedInError) Error() string {
	if e.profile == "default" {
		return "not logged in"
	}
	return fmt.Sprintf("not logged in (profile %q)", e.profile)
}

// keyOriginError refuses to send a profile's stored key to an API other than the one it was
// logged in for. It is a usage error (exit 2): the command named the wrong API, the key is fine.
type keyOriginError struct {
	profile   string
	keyOrigin string // the origin the key was checked against at auth login
	target    string // the origin this command would have sent it to
	via       string // where the target came from: --base-url, VBER_BASE_URL or profile
}

func (e *keyOriginError) Error() string {
	via := ""
	if e.via != "profile" {
		via = " (" + e.via + ")"
	}
	return fmt.Sprintf("The stored key of profile %q is for %s; it was not sent to %s%s", e.profile, e.keyOrigin, e.target, via)
}

func (e *keyOriginError) hint() string {
	bin, env := brand.Binary, brand.EnvPrefix+"API_KEY"
	if e.via == "profile" {
		// base_url was changed after the key was stored: log in again for the new API.
		profile := ""
		if e.profile != "default" {
			profile = " --profile " + e.profile
		}
		return "log in for this API: " + bin + " auth login" + profile + "  (or set " + env + ")"
	}
	return "use a profile for that API: " + bin + " auth login --profile <name> --base-url " + e.target + "  (or set " + env + ")"
}

// taskEndedError reports a task that finished without succeeding.
type taskEndedError struct{ task *api.Task }

func (e *taskEndedError) Error() string {
	if e.task.Status == "canceled" {
		return "task " + e.task.ID + " was canceled"
	}
	if e.task.Error != nil {
		return fmt.Sprintf("task failed: %s (%s)", e.task.Error.Message, e.task.Error.Code)
	}
	return "task " + e.task.ID + " failed"
}

// waitTimeoutError: --timeout elapsed before the task ended. The task carries on; status and
// position are its last state (position only while queued).
type waitTimeoutError struct {
	id       string
	status   string
	position *int
}

func (e *waitTimeoutError) state() string {
	switch {
	case e.status == "queued" && e.position != nil:
		return fmt.Sprintf("queued (position %d)", *e.position)
	case e.status != "":
		return e.status
	}
	return "running"
}

func (e *waitTimeoutError) Error() string { return "task " + e.id + " is still " + e.state() }

// hintError gives an API error a hint that needs the command's context (a task ID); everything
// else (exit code, --json fields) still comes from the error it wraps.
type hintError struct {
	err  error
	hint string
}

func (e *hintError) Error() string { return e.err.Error() }

func (e *hintError) Unwrap() error { return e.err }

// taskPollError: the wait for a task ended because its state could not be read. The task exists and
// may still run (and be charged), so the error always names it, and the idempotency key it was
// created under when this command created it. Type, code and exit code are those of the error it
// wraps.
type taskPollError struct {
	err     error
	taskID  string
	idemKey string
	// follow: point at tasks wait. Not when the API refused the very first read of a task ID given
	// on the command line (a mistyped ID): waiting for it again fails the same way.
	follow bool
}

func (e *taskPollError) Error() string { return e.err.Error() + " (" + e.taskID + ")" }

func (e *taskPollError) Unwrap() error { return e.err }

// hint names the command that follows the task, after what the cause itself asks for (a new login).
func (a *App) taskPollHint(ctx context.Context, e *taskPollError) string {
	follow := "the task may still be running; follow it instead of starting another: " + brand.Binary + " tasks wait " + e.taskID
	cause := ""
	if _, transient := transientPoll(e.err); !transient {
		_, cause, _ = a.describe(ctx, e.err)
	}
	switch {
	case !e.follow:
		return cause
	case cause != "":
		return cause + "   (" + follow + ")"
	}
	return follow
}

// rerunHint says how to get the result of a billable request whose outcome is not known, without
// paying twice; "" when nothing reached the API. A refusal that says nothing about an earlier, lost
// attempt keeps its own hint beside it.
func (a *App) rerunHint(ctx context.Context, ua *api.UnansweredError) string {
	if !ua.Sent {
		return ""
	}
	rerun := "rerun the same command with --idempotency-key " + ua.IdempotencyKey
	var ae *api.Error
	switch {
	case !errors.As(ua.Err, &ae):
		return rerun + " to get its result without paying twice"
	case ae.InProgress():
		return "wait for it to finish, then " + rerun + " to get its result without paying twice"
	case ae.Status >= 500:
		return rerun + ": it runs again only if the first request did not go through"
	}
	hint := rerun + ": an earlier attempt may have run, and this never charges it twice"
	if own := a.hintFor(ctx, ae); own != "" {
		hint = own + "; then " + hint
	}
	return hint
}

type signatureError struct{ err error }

func (e *signatureError) Error() string { return "invalid signature: " + e.err.Error() }

func (e *signatureError) Unwrap() error { return e.err }

// interruptedError reports Ctrl-C while waiting, with what to do next. When a task was created it
// names it, and the idempotency key it was created under: a rerun under that key returns the same
// task instead of creating (and paying for) a second one.
type interruptedError struct {
	hint    string
	taskID  string
	idemKey string
}

func (e *interruptedError) Error() string { return "interrupted" }

// resultSaveError: the request ran and was charged, but its result could not be written to disk.
// The result is printed before it; the error names the task or request and how to get the files
// without paying again.
type resultSaveError struct {
	err       error
	taskID    string
	requestID string
	idemKey   string
	hint      string
}

func (e *resultSaveError) Error() string { return "the result was not saved: " + e.err.Error() }

func (e *resultSaveError) Unwrap() error { return e.err }

// classify maps an error to its exit code.
func classify(err error) int {
	var (
		ae   *api.Error
		ue   *usageError
		ko   *keyOriginError
		nl   *notLoggedInError
		te   *taskEndedError
		we   *waitTimeoutError
		se   *signatureError
		ne   *api.NetworkError
		ie   *interruptedError
		de   *declinedError
		rs   *resultSaveError
		uerr *url.Error
	)
	switch {
	case errors.As(err, &ie), errors.As(err, &de), errors.Is(err, context.Canceled):
		return exitcode.Interrupted
	case errors.As(err, &rs):
		// The request succeeded; only writing its files failed (a download error inside is not
		// "the API could not be reached").
		return exitcode.Failure
	case errors.As(err, &ae):
		return exitcode.ForErrorType(ae.Type)
	case errors.As(err, &ue), errors.As(err, &ko):
		return exitcode.Usage
	case errors.As(err, &nl):
		return exitcode.Auth
	case errors.As(err, &te):
		if te.task.Status == "canceled" {
			return exitcode.Canceled
		}
		if te.task.Error != nil {
			return exitcode.ForErrorType(te.task.Error.Type)
		}
		return exitcode.Server
	case errors.As(err, &we):
		return exitcode.WaitTimeout
	case errors.As(err, &se):
		return exitcode.Signature
	case errors.As(err, &ne), errors.As(err, &uerr), errors.Is(err, context.DeadlineExceeded):
		return exitcode.Network
	case errors.Is(err, api.ErrFileRejected):
		return exitcode.InvalidRequest
	case isCobraUsage(err):
		return exitcode.Usage
	}
	return exitcode.Failure
}

func isCobraUsage(err error) bool {
	m := err.Error()
	for _, p := range []string{"unknown command", "unknown flag", "unknown shorthand flag", "flag needs an argument",
		"invalid argument", "accepts ", "requires at least", "requires at most", "required flag", "if any flags in the group"} {
		if strings.HasPrefix(m, p) || strings.Contains(m, " "+p) {
			return true
		}
	}
	return false
}

// errorKind names CLI-side failures in --json error output.
func errorKind(err error, code int) (typ, c string) {
	var ae *api.Error
	var te *taskEndedError
	switch {
	case errors.As(err, &ae):
		return ae.Type, ae.Code
	case errors.As(err, &te) && te.task.Error != nil:
		return te.task.Error.Type, te.task.Error.Code
	}
	for _, row := range exitcode.Table {
		if row.Code == code {
			return "cli_error", row.Name
		}
	}
	return "cli_error", "failure"
}

// reportError prints the failure to stderr: one styled block for people, one JSON object for
// machines (--json).
func (a *App) reportError(ctx context.Context, err error, code int) {
	if a.jsonOutSafe() {
		typ, c := errorKind(err, code)
		obj := map[string]any{"type": typ, "code": c, "message": err.Error(), "exit_code": code}
		var ae *api.Error
		if errors.As(err, &ae) {
			obj["message"] = ae.Message
			if ae.Param != "" {
				obj["param"] = ae.Param
			}
			if ae.RequestID != "" {
				obj["request_id"] = ae.RequestID
			}
			if ae.Details != nil {
				obj["details"] = ae.Details
			}
			if ae.RetryAfter > 0 {
				obj["retry_after"] = int(ae.RetryAfter.Seconds())
			}
			if ae.Cost != "" {
				obj["cost"] = ae.Cost
			}
		}
		var te *taskEndedError
		if errors.As(err, &te) {
			obj["task_id"] = te.task.ID
			if te.task.Error != nil {
				obj["message"] = te.task.Error.Message
				if te.task.Error.Param != "" {
					obj["param"] = te.task.Error.Param
				}
			}
		}
		var we *waitTimeoutError
		if errors.As(err, &we) {
			obj["task_id"] = we.id
			if we.status != "" {
				obj["status"] = we.status
			}
			if we.position != nil {
				obj["queue_position"] = *we.position
			}
		}
		var he *hintError
		if errors.As(err, &he) {
			obj["hint"] = he.hint
		}
		var ie *interruptedError
		if errors.As(err, &ie) {
			if ie.taskID != "" {
				obj["task_id"] = ie.taskID
			}
			if ie.idemKey != "" {
				obj["idempotency_key"] = ie.idemKey
			}
		}
		var rs *resultSaveError
		if errors.As(err, &rs) {
			if rs.taskID != "" {
				obj["task_id"] = rs.taskID
			}
			if rs.requestID != "" {
				obj["request_id"] = rs.requestID
			}
			if rs.idemKey != "" {
				obj["idempotency_key"] = rs.idemKey
			}
			obj["hint"] = rs.hint
		}
		var ua *api.UnansweredError
		if errors.As(err, &ua) {
			// The key the request went out with: repeating it under this key returns the first
			// result if the API did receive it, and runs it once if it did not.
			obj["idempotency_key"] = ua.IdempotencyKey
			if hint := a.rerunHint(ctx, ua); hint != "" {
				obj["hint"] = hint
			}
		}
		var pe *taskPollError
		if errors.As(err, &pe) {
			obj["task_id"] = pe.taskID
			if pe.idemKey != "" {
				obj["idempotency_key"] = pe.idemKey
			}
			if hint := a.taskPollHint(ctx, pe); hint != "" {
				obj["hint"] = hint
			}
		}
		b, _ := json.Marshal(map[string]any{"error": obj})
		fmt.Fprintln(a.Stderr, string(b))
		return
	}
	st := a.errs()
	msg, hint, detail := a.describe(ctx, err)
	fmt.Fprintf(a.Stderr, "  %s %s\n", st.Danger(ui.GlyphFail), ui.Sanitize(msg))
	if detail != "" {
		fmt.Fprintf(a.Stderr, "    %s\n", st.Dim(detail))
	}
	if hint != "" {
		fmt.Fprintf(a.Stderr, "    %s %s\n", st.Accent(ui.GlyphArrow), hint)
	}
}

// jsonOutSafe works before setup ran (flag errors).
func (a *App) jsonOutSafe() bool {
	if a.opts.json {
		return true
	}
	if a.cfg == nil {
		return a.env("OUTPUT") == "json"
	}
	return a.jsonOut()
}

func (a *App) describe(ctx context.Context, err error) (msg, hint, detail string) {
	bin := brand.Binary
	var (
		ae *api.Error
		ue *usageError
		ko *keyOriginError
		nl *notLoggedInError
		te *taskEndedError
		we *waitTimeoutError
		ne *api.NetworkError
		ie *interruptedError
		ua *api.UnansweredError
		rs *resultSaveError
		he *hintError
		pe *taskPollError
	)
	switch {
	case errors.As(err, &pe):
		msg, _, detail = a.describe(ctx, pe.err)
		if detail != "" {
			detail += "  " + ui.GlyphDot + "  "
		}
		return msg, a.taskPollHint(ctx, pe), detail + pe.taskID
	case errors.As(err, &he):
		msg, _, detail = a.describe(ctx, he.err)
		return msg, he.hint, detail
	case errors.As(err, &rs):
		msg = capitalize(rs.Error())
		if errors.Is(err, context.Canceled) {
			msg = "Interrupted while saving the result"
		}
		// The task or request is on the result card printed just above.
		return msg, rs.hint, ""
	case errors.As(err, &ua) && ua.Sent && errors.As(ua.Err, &ae):
		msg, _, detail = a.describe(ctx, ae)
		return msg, a.rerunHint(ctx, ua), detail
	case errors.As(err, &ua) && ua.Sent:
		msg = "Interrupted"
		if !errors.Is(err, context.Canceled) {
			msg = capitalize(ua.Error())
		}
		return msg, a.rerunHint(ctx, ua), "The request may have reached the API."
	case errors.As(err, &ie):
		return "Interrupted", ie.hint, ""
	case errors.Is(err, context.Canceled):
		return "Interrupted", "", ""
	case errors.As(err, &ae):
		msg = ae.Message
		if ae.Param != "" {
			msg += " (" + ae.Param + ")"
		}
		var parts []string
		parts = append(parts, ae.Code)
		if ae.RequestID != "" {
			parts = append(parts, ae.RequestID)
		}
		detail = strings.Join(parts, "  "+ui.GlyphDot+"  ")
		hint = a.hintFor(ctx, ae)
		return msg, hint, detail
	case errors.As(err, &ue):
		return ue.msg, ue.hint, ""
	case errors.As(err, &ko):
		return ko.Error(), ko.hint(), ""
	case errors.As(err, &nl):
		profile := ""
		if nl.profile != "default" {
			profile = " --profile " + nl.profile
		}
		return capitalize(nl.Error()), "run: " + bin + " auth login" + profile + "  (or set " + brand.EnvPrefix + "API_KEY)", ""
	case errors.As(err, &te):
		if te.task.Status == "canceled" {
			return "Task " + te.task.ID + " was canceled", "", ""
		}
		if te.task.Error != nil {
			return "Task failed: " + te.task.Error.Message, "", te.task.Error.Code + "  " + ui.GlyphDot + "  " + te.task.ID
		}
		return capitalize(te.Error()), "", ""
	case errors.As(err, &we):
		hint = "keep waiting: " + bin + " tasks wait " + we.id
		if we.status == "queued" {
			hint += "   (or cancel it, free while queued: " + bin + " tasks cancel " + we.id + ")"
		}
		return "Still " + we.state() + " after the timeout: " + we.id, hint, "The task carries on."
	case errors.As(err, &ne):
		return capitalize(ne.Error()), "check your connection and the base URL (" + bin + " config get base_url)", ""
	case errors.Is(err, context.DeadlineExceeded):
		return "The request timed out", "", ""
	}
	return capitalize(err.Error()), "", ""
}

// topUpHint says where to add funds.
func (a *App) topUpHint() string {
	if a.cfg != nil && a.baseURL() == build.DefaultBaseURL {
		return "top up in the console: " + strings.TrimRight(build.ConsoleURL, "/") + "/billing"
	}
	return "top up under Billing in the console; check the balance with: " + brand.Binary + " account"
}

func (a *App) hintFor(ctx context.Context, e *api.Error) string {
	bin := brand.Binary
	switch e.Code {
	case "invalid_api_key", "revoked_api_key":
		return "log in with a valid key: " + bin + " auth login"
	case "insufficient_balance":
		return a.topUpHint()
	case "spend_limit_exceeded":
		return "check your limits: " + bin + " usage"
	case "max_cost_estimate_exceeded":
		return a.limitHint()
	case "concurrency_limit_exceeded":
		d := e.Details
		switch {
		case d != nil && d.Limit != nil && *d.Limit == 0 && d.Pool() != "":
			verb := " are"
			if d.Model != nil && *d.Model != "" {
				verb = " is"
			}
			return d.Pool() + verb + " not available to this account; see the limits: " + bin + " account"
		case d != nil && d.Limit != nil && d.Pool() != "":
			return fmt.Sprintf("%s%s; see the limits: %s account", slotsInUse(*d.Limit, d.Pool()), retryIn(e), bin)
		case d != nil && d.Limit != nil && *d.Limit == 0:
			// The API key's own limit (no pool named) is 0: waiting does not help, and the client
			// does not retry it (api.Error.ZeroLimit).
			return "this API key's concurrency limit is 0, so it can start nothing; raise it under API keys in the console" + a.consoleLink("/keys")
		case d != nil && d.Limit != nil:
			return fmt.Sprintf("%s%s; its limit is set under API keys in the console", slotsInUse(*d.Limit, "this API key"), retryIn(e))
		}
		return "wait for a request or task to finish; see the limits: " + bin + " account"
	case "queue_full":
		d := e.Details
		if d != nil && d.Queued != nil && d.Pool() != "" {
			return fmt.Sprintf("%d tasks for %s are already waiting%s, or cancel queued ones: %s tasks list --status queued",
				*d.Queued, d.Pool(), retryIn(e), bin)
		}
		return "retry later, or cancel queued tasks: " + bin + " tasks list --status queued"
	case "task_not_cancellable":
		return "only a queued task can be canceled; a running one is charged only for what it produces"
	case "rate_limit_exceeded", "rejection_rate_exceeded", "service_unavailable":
		if e.RetryAfter > 0 {
			return fmt.Sprintf("retry in %s", ui.Duration(e.RetryAfter))
		}
		return "retry in a moment"
	case "model_not_found":
		return "list models: " + bin + " models list"
	case "model_retired":
		// The message already says when it was retired; the hint is what to run instead.
		if d := e.Details; d != nil && d.Replacement != nil && *d.Replacement != "" {
			next := ui.Sanitize(*d.Replacement)
			return "run the same command with " + next + "  (its inputs and price: " + bin + " models get " + next + ")"
		}
		return "no replacement is named; pick another model: " + bin + " models list"
	case "scope_not_allowed":
		return a.scopeHint(ctx, e)
	case "idempotency_key_reused":
		return "use a new --idempotency-key for a different request"
	}
	if charged(e.Cost) {
		// A stream that failed after delivering output: that output is charged and the key now
		// replays this error, so the same --idempotency-key can never run it again.
		return "charged " + ui.Money(e.Cost) + " for the output delivered before the failure; the same " +
			"idempotency key only returns this error again, so run it with a new --idempotency-key (or none)"
	}
	return ""
}

// retryIn is "; retry in 30s" when the API sent Retry-After.
// slotsInUse says that every slot of a concurrency limit is taken: "the 1 slot for X is in use (a
// request or a started task)", "all 3 slots for X are in use (requests and started tasks)".
func slotsInUse(n int, of string) string {
	if n == 1 {
		return "the 1 slot for " + of + " is in use (a request or a started task)"
	}
	return fmt.Sprintf("all %d slots for %s are in use (requests and started tasks)", n, of)
}

// consoleLink is ": <console URL><path>" when the CLI talks to the production API, whose console
// it knows; "" otherwise (another deployment's console lives elsewhere).
func (a *App) consoleLink(path string) string {
	if a.cfg != nil && a.baseURL() == build.DefaultBaseURL {
		return ": " + strings.TrimRight(build.ConsoleURL, "/") + path
	}
	return ""
}

func retryIn(e *api.Error) string {
	if e.RetryAfter > 0 {
		return "; retry in " + ui.Duration(e.RetryAfter)
	}
	return ""
}

// charged reports whether a failure's cost (X-Cost, or a stream's usage.cost) is above zero.
func charged(cost string) bool {
	n, err := ui.ParseNano(cost)
	return cost != "" && err == nil && n > 0
}

// scopeHint says why the key was refused. The API answers scope_not_allowed to an agent key on
// every /v1 call (it works only with the MCP server) and to a read-only key on writes, so the hint
// comes from the key itself: the message names the MCP endpoint for an agent key, and otherwise
// GET /v1/account, which every key but an agent key may read, says what the key is.
func (a *App) scopeHint(ctx context.Context, e *api.Error) string {
	bin := brand.Binary
	generic := "this key's scope does not allow this command; see the key with: " + bin + " auth status"
	if a.keyClient == nil {
		return generic
	}
	agent := "agent keys work only with the MCP server (" + strings.TrimRight(a.keyClient.BaseURL(), "/") +
		"/mcp); use a regular or sandbox key for " + bin
	if strings.Contains(strings.ToLower(e.Message), "mcp") {
		return agent
	}
	ctx, cancel := context.WithTimeout(ctx, scopeLookupTimeout)
	defer cancel()
	acct, _, err := a.keyClient.GetAccount(ctx)
	var ae *api.Error
	switch {
	case errors.As(err, &ae) && ae.Code == "scope_not_allowed":
		return agent
	case err == nil && slices.Contains(acct.Key.Scopes, "read_only"):
		return "this key is read-only; use a key with full access"
	}
	return generic
}

// scopeLookupTimeout bounds the account lookup behind a scope_not_allowed hint.
const scopeLookupTimeout = 3 * time.Second

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// cutOff reports a keyed request whose answer broke off after the API had started sending it (a
// chat stream, a speech body): the request was received, so a rerun under key returns the same
// result instead of running it again.
func cutOff(ctx context.Context, client *api.Client, key string, err error) error {
	if ctx.Err() != nil {
		err = ctx.Err()
	} else {
		err = &api.NetworkError{Err: err, Host: client.Host(), Sent: true}
	}
	return &api.UnansweredError{Err: err, IdempotencyKey: key, Sent: true, Host: client.Host()}
}

// unreadable reports a success whose body is not the documented answer: the request ran, so its key
// (none on a dry run) gets the result again.
func unreadable(client *api.Client, key string, err error) error {
	err = fmt.Errorf("unexpected answer: %w", err)
	if key == "" {
		return err
	}
	return &api.UnansweredError{Err: err, IdempotencyKey: key, Sent: true, Host: client.Host()}
}

// readTracker remembers the error of the reader it wraps, to tell a broken response body from a
// failure of the destination in io.Copy.
type readTracker struct {
	r   io.Reader
	err error
}

func (t *readTracker) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		t.err = err
	}
	return n, err
}
