package vber

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	mrand "math/rand/v2"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// RequestOption adjusts one call.
type RequestOption func(*callOptions)

type callOptions struct {
	idempotencyKey string
	timeout        time.Duration
	maxRetries     *int
	headers        http.Header
	wait           int
}

// WithIdempotencyKey sets the Idempotency-Key of a POST (default: generated per call, reused by retries).
func WithIdempotencyKey(key string) RequestOption {
	return func(o *callOptions) { o.idempotencyKey = key }
}

// WithRequestTimeout bounds one attempt of this call.
func WithRequestTimeout(d time.Duration) RequestOption { return func(o *callOptions) { o.timeout = d } }

// WithRetries overrides the client's retry count for this call.
func WithRetries(n int) RequestOption { return func(o *callOptions) { o.maxRetries = &n } }

// WithRequestHeader adds a header to this call.
func WithRequestHeader(key, value string) RequestOption {
	return func(o *callOptions) {
		if o.headers == nil {
			o.headers = http.Header{}
		}
		o.headers.Set(key, value)
	}
}

// WithWait sends Prefer: wait=N (1–60 s) on task and video creation: the call returns as soon as
// the task finishes, or its current state after N seconds.
func WithWait(d time.Duration) RequestOption {
	return func(o *callOptions) {
		s := int(math.Round(d.Seconds()))
		o.wait = min(60, max(1, s))
	}
}

type call struct {
	method   string
	path     string // API path, or an absolute URL when external
	query    url.Values
	body     any    // JSON body
	raw      []byte // pre-encoded body (multipart, pre-signed PUT)
	ctype    string // content type of raw
	headers  http.Header
	external bool // CDN / pre-signed storage: no key, no default headers, no Idempotency-Key
	stream   bool // keep the body open (streams, downloads)
	redirect bool // a 3xx is a success (the SDK follows it itself)
}

// codeInProgress is the 409 of a request whose first attempt, under the same Idempotency-Key, is
// still running.
const codeInProgress = "request_in_progress"

// inProgressWait is how long one call goes on repeating a request answered request_in_progress: the
// API's own limit on a synchronous call, after which the first attempt has ended either way.
var inProgressWait = 10 * time.Minute

var retryStatus = map[int]bool{409: true, 429: true, 503: true}

// retryable: a retried status, except a 409 that is not request_in_progress (a task that can no
// longer be canceled stays so) and a 429 concurrency_limit_exceeded of a pool whose limit is 0
// (the model is not available to the account, or the API key's own limit is 0; waiting does not
// change that).
func retryable(e *APIError) bool {
	switch {
	case !retryStatus[e.Status]:
		return false
	case e.Status == http.StatusConflict:
		return e.Code == "" || e.Code == codeInProgress
	}
	return !limitIsZero(e)
}

func limitIsZero(e *APIError) bool {
	return e.Code == "concurrency_limit_exceeded" && e.Details != nil && e.Details.Limit == 0
}

// transient: a failed poll that says nothing about the task, so waiting for it goes on.
func transient(err error) bool {
	var conn *ConnectionError
	if errors.As(err, &conn) {
		return true
	}
	var e *APIError
	if !errors.As(err, &e) {
		return false
	}
	return e.Status == http.StatusRequestTimeout || e.Status >= 500 ||
		e.Status == http.StatusTooManyRequests && !limitIsZero(e)
}

func userAgent() string {
	return "vber-sdk-go/" + Version + " (" + runtime.Version() + "; " + runtime.GOOS + "/" + runtime.GOARCH + ")"
}

func newIdempotencyKey() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b)
	return "sdk-" + h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// callerWait is the longest Prefer: wait (seconds) sent through a RoundTripper of the caller's,
// whose own timeouts the SDK can neither see nor raise.
const callerWait = 20

func backoff(attempt int) time.Duration {
	base := math.Min(0.5*math.Pow(2, float64(attempt)), 8)
	return time.Duration(base * (1 - mrand.Float64()*0.25) * float64(time.Second))
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// do sends a call with retries. For buffered calls the body is read and returned; for stream
// calls the response is returned with its body open (and a cancel func to release it).
func (c *Client) do(ctx context.Context, cl call, opts []RequestOption) (*http.Response, []byte, ResponseMeta, context.CancelFunc, error) {
	var o callOptions
	for _, f := range opts {
		f(&o)
	}
	retries := c.cfg.maxRetries
	if o.maxRetries != nil {
		retries = *o.maxRetries
	}
	timeout := c.cfg.timeout
	if o.timeout > 0 {
		timeout = o.timeout
	}
	hc := *c.cfg.httpClient
	if o.wait > 0 {
		// The attempt must outlast the server-side wait, or a created task is reported as a timeout.
		rt := hc.Transport
		if rt == nil {
			rt = http.DefaultTransport
		}
		if tr, ok := rt.(*http.Transport); ok {
			if tr != nil && tr.ResponseHeaderTimeout > 0 {
				// That limit cannot be raised for one call: wait less than it, or not at all.
				o.wait = max(0, min(o.wait, int((tr.ResponseHeaderTimeout-15*time.Second)/time.Second)))
			}
		} else {
			// A RoundTripper of the caller (a wrapper, a proxy) may carry a timeout of its own that
			// cannot be seen or raised: ask for a wait short enough for any sensible one.
			o.wait = min(o.wait, callerWait)
		}
		outlast := time.Duration(o.wait+15) * time.Second
		timeout = max(timeout, outlast)
		if hc.Timeout > 0 {
			hc.Timeout = max(hc.Timeout, outlast)
		}
	}

	target := cl.path
	key := ""
	header := http.Header{}
	header.Set("User-Agent", userAgent())
	if !cl.external {
		target = c.cfg.baseURL + cl.path
		header.Set("Accept", "application/json")
		for k, v := range c.cfg.headers {
			header[k] = v
		}
		if c.cfg.apiKey != "" {
			header.Set("Authorization", "Bearer "+c.cfg.apiKey)
		}
		if cl.method == http.MethodPost {
			key = o.idempotencyKey
			if key == "" {
				key = newIdempotencyKey()
			}
			header.Set("Idempotency-Key", key)
		}
		if o.wait > 0 {
			header.Set("Prefer", "wait="+strconv.Itoa(o.wait))
		}
	}
	for k, v := range cl.headers {
		header[k] = v
	}
	for k, v := range o.headers {
		header[k] = v
	}
	if len(cl.query) > 0 {
		target += "?" + cl.query.Encode()
	}
	var payload []byte
	switch {
	case cl.raw != nil:
		payload = cl.raw
		if cl.ctype != "" {
			header.Set("Content-Type", cl.ctype)
		}
	case cl.body != nil:
		b, err := json.Marshal(cl.body)
		if err != nil {
			return nil, nil, ResponseMeta{}, nil, fmt.Errorf("vber: encoding the request: %w", err)
		}
		payload = b
		header.Set("Content-Type", "application/json")
	}

	if cl.external {
		hc.CheckRedirect = transferRedirects(hc.CheckRedirect)
	} else {
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}

	// How often, and for how long in all, the call has waited for its first attempt to finish.
	var busy int
	var waited time.Duration
	for attempt := 0; ; attempt++ {
		last := attempt >= retries
		// A buffered attempt is bounded, reading its body included; a stream lives as long as ctx.
		var actx context.Context
		var cancel context.CancelFunc
		if cl.stream {
			actx, cancel = context.WithCancel(ctx)
		} else {
			actx, cancel = context.WithTimeout(ctx, timeout)
		}
		req, err := http.NewRequestWithContext(actx, cl.method, target, bytes.NewReader(payload))
		if err != nil {
			cancel()
			return nil, nil, ResponseMeta{}, nil, fmt.Errorf("vber: building the request: %w", err)
		}
		if payload == nil {
			req.Body = nil
		}
		req.Header = header.Clone()
		resp, err := hc.Do(req)
		if err == nil && resp.Request == nil {
			// A custom RoundTripper (WithHTTPClient) may leave it unset.
			resp.Request = req
		}
		if err != nil {
			cancel()
			if ctx.Err() != nil {
				return nil, nil, ResponseMeta{}, nil, ctx.Err()
			}
			var refused *redirectError
			if errors.As(err, &refused) {
				// Not retried, and without the *url.Error around it: that names the full URL,
				// signature included.
				return nil, nil, ResponseMeta{}, nil, refused
			}
			cerr := &ConnectionError{Timeout: isTimeout(err), Err: hostOnly(err), IdempotencyKey: key}
			if !last {
				if e := sleepCtx(ctx, backoff(attempt)); e != nil {
					return nil, nil, ResponseMeta{}, nil, e
				}
				continue
			}
			return nil, nil, ResponseMeta{}, nil, cerr
		}
		meta := metaOf(resp, key)
		ok := resp.StatusCode >= 200 && resp.StatusCode < 300 || (cl.redirect && resp.StatusCode >= 300 && resp.StatusCode < 400)
		if ok && cl.stream {
			return resp, nil, meta, cancel, nil
		}
		var stalled *time.Timer
		if cl.stream { // refused: what is left to read is an ordinary error body
			stalled = time.AfterFunc(timeout, cancel)
		}
		body, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if stalled != nil && !stalled.Stop() && rerr != nil {
			rerr = context.DeadlineExceeded
		}
		cancel()
		if rerr != nil {
			if ctx.Err() != nil {
				return nil, nil, ResponseMeta{}, nil, ctx.Err()
			}
			cerr := &ConnectionError{Timeout: isTimeout(rerr), Err: rerr, IdempotencyKey: key}
			if !last {
				if e := sleepCtx(ctx, backoff(attempt)); e != nil {
					return nil, nil, ResponseMeta{}, nil, e
				}
				continue
			}
			return nil, nil, ResponseMeta{}, nil, cerr
		}
		if ok {
			return resp, body, meta, func() {}, nil
		}
		var apiErr *APIError
		if cl.external && !c.isAPIHost(resp.Request.URL) {
			apiErr = downloadError(resp, resp.Request)
		} else {
			apiErr = makeAPIError(resp.StatusCode, body, resp.Header)
		}
		apiErr.IdempotencyKey = key
		if key != "" && retries > 0 && apiErr.Status == http.StatusConflict && apiErr.Code == codeInProgress {
			// An earlier attempt is still running. Giving up here loses its result, and running the
			// call again under a new key pays for it twice: wait for it, outside the retry count.
			delay := apiErr.RetryAfter
			if delay <= 0 {
				delay = backoff(busy)
			}
			if apiErr.RetryAfter > c.cfg.maxRetryDelay || waited+delay > inProgressWait {
				return nil, nil, ResponseMeta{}, nil, apiErr
			}
			if e := sleepCtx(ctx, delay); e != nil {
				return nil, nil, ResponseMeta{}, nil, e
			}
			waited += delay
			busy++
			attempt--
			continue
		}
		if !last {
			var delay time.Duration = -1
			if cl.external && resp.StatusCode >= 500 {
				delay = backoff(attempt)
			} else if !cl.external && retryable(apiErr) {
				if apiErr.RetryAfter > 0 {
					if apiErr.RetryAfter <= c.cfg.maxRetryDelay {
						delay = apiErr.RetryAfter
					}
				} else if resp.Header.Get("Retry-After") == "" {
					delay = backoff(attempt)
				} else {
					delay = 0
				}
			}
			if delay >= 0 {
				if e := sleepCtx(ctx, delay); e != nil {
					return nil, nil, ResponseMeta{}, nil, e
				}
				continue
			}
		}
		return nil, nil, ResponseMeta{}, nil, apiErr
	}
}

// hostOnly keeps the *url.Error of a failed request but names only its scheme and host: the URL
// of a result file or a pre-signed upload carries its signature in the query.
func hostOnly(err error) error {
	ue, ok := err.(*url.Error)
	if !ok {
		return err
	}
	shown := ""
	if u, perr := url.Parse(ue.URL); perr == nil {
		shown = u.Scheme + "://" + u.Host
	}
	return &url.Error{Op: ue.Op, URL: shown, Err: ue.Err}
}

func isTimeout(err error) bool {
	var t interface{ Timeout() bool }
	return errors.As(err, &t) && t.Timeout()
}

func metaOf(resp *http.Response, key string) ResponseMeta {
	h := resp.Header
	m := ResponseMeta{StatusCode: resp.StatusCode, RequestID: h.Get("X-Request-Id"), Cost: h.Get("X-Cost"), IdempotencyKey: key, Header: h}
	if v := h.Get("X-Ratelimit-Limit"); v != "" {
		limit, _ := strconv.Atoi(v)
		rem, _ := strconv.Atoi(h.Get("X-Ratelimit-Remaining"))
		reset, _ := strconv.Atoi(h.Get("X-Ratelimit-Reset"))
		m.RateLimit = &RateLimit{Limit: limit, Remaining: rem, Reset: reset}
	}
	if v := h.Get("X-Concurrency-Limit"); v != "" {
		limit, _ := strconv.Atoi(v)
		rem, _ := strconv.Atoi(h.Get("X-Concurrency-Remaining"))
		m.Concurrency = &ConcurrencySlots{Limit: limit, Remaining: rem}
	}
	return m
}

// isAPIHost reports whether u is on the API's own origin (the configured base URL): the same
// scheme, host (case-insensitive) and effective port.
func (c *Client) isAPIHost(u *url.URL) bool {
	base, err := url.Parse(c.cfg.baseURL)
	return err == nil && u != nil && originOf(u) == originOf(base)
}

// defaultPort is the port a scheme implies when the URL names none.
func defaultPort(scheme string) string {
	switch strings.ToLower(scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}

// originOf is scheme://host:port with the scheme and host lowercased and the port made explicit.
func originOf(u *url.URL) string {
	port := u.Port()
	if port == "" {
		port = defaultPort(u.Scheme)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

// shownHost is the host named in a transfer error: the lowercased host name, plus :port only when
// the port is not the scheme's default.
func shownHost(u *url.URL) string {
	if u == nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if p := u.Port(); p != "" && p != defaultPort(u.Scheme) {
		host += ":" + p
	}
	return host
}

// maxRedirects is the most redirects a transfer to or from a CDN or storage host follows.
const maxRedirects = 5

// redirectError is a redirect a transfer refused: past maxRedirects, or from https to http.
type redirectError struct{ msg string }

func (e *redirectError) Error() string { return "vber: " + e.msg }

// transferRedirects is the redirect policy of a transfer to or from a CDN or storage host: at most
// maxRedirects, never from https to http, then the caller's own policy (WithHTTPClient), if any.
func transferRedirects(next func(*http.Request, []*http.Request) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		prev := via[len(via)-1].URL
		what := "downloading the file from "
		if via[0].Method != http.MethodGet {
			what = "uploading the file to "
		}
		if len(via) > maxRedirects {
			return &redirectError{"too many redirects " + what + shownHost(prev)}
		}
		if strings.EqualFold(prev.Scheme, "https") && strings.EqualFold(req.URL.Scheme, "http") {
			return &redirectError{"refusing a redirect from https to http " + what + shownHost(prev)}
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
}

// downloadError is the error of a failed download from (or upload to) a CDN or storage host:
// classified by status only, and neither the message nor the error carries the body (a storage
// error names its bucket and object key). req is the request that answered (after redirects).
func downloadError(resp *http.Response, req *http.Request) *APIError {
	msg := fmt.Sprintf("could not download the file: HTTP %d from %s", resp.StatusCode, shownHost(req.URL))
	if req.Method != http.MethodGet {
		msg = fmt.Sprintf("could not upload the file: HTTP %d to %s", resp.StatusCode, shownHost(req.URL))
	}
	e := &APIError{
		Status:  resp.StatusCode,
		Header:  resp.Header,
		Message: msg,
		class:   classByStatus[resp.StatusCode],
	}
	e.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	return e
}

// makeAPIError builds the typed error of an error body: the platform envelope or the Anthropic one
// of /v1/messages; the class follows the code, then the HTTP status (0 for a stream error event).
func makeAPIError(status int, body []byte, h http.Header) *APIError {
	var env struct {
		Error *struct {
			Type      string        `json:"type"`
			Code      string        `json:"code"`
			Message   string        `json:"message"`
			Param     string        `json:"param"`
			RequestID string        `json:"request_id"`
			Details   *ErrorDetails `json:"details"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	_ = json.Unmarshal(body, &env)
	e := &APIError{Status: status, Header: h, Body: body}
	if env.Error != nil {
		e.Type, e.Code, e.Message, e.Param, e.Details = env.Error.Type, env.Error.Code, env.Error.Message, env.Error.Param, env.Error.Details
		e.RequestID = env.Error.RequestID
	}
	if e.RequestID == "" {
		e.RequestID = env.RequestID
	}
	if e.RequestID == "" && h != nil {
		e.RequestID = h.Get("X-Request-Id")
	}
	if e.Message == "" {
		switch {
		case len(body) > 0 && env.Error == nil:
			e.Message = strings.TrimSpace(string(body[:min(len(body), 500)]))
		case status != 0:
			e.Message = "HTTP " + strconv.Itoa(status)
		default:
			e.Message = "the stream ended with an error event"
		}
	}
	if h != nil {
		e.RetryAfter = parseRetryAfter(h.Get("Retry-After"))
	}
	if cls, ok := classByCode[e.Code]; ok {
		e.class = cls
	} else {
		e.class = classByStatus[status]
	}
	return e
}

// MakeAPIError exposes the error mapping (e.g. for a stored error body).
func MakeAPIError(status int, body []byte, h http.Header) *APIError {
	return makeAPIError(status, body, h)
}

// getJSON / postJSON decode into a response type and attach its meta.
func doJSON[T any](ctx context.Context, c *Client, cl call, opts []RequestOption) (*T, error) {
	_, body, meta, _, err := c.do(ctx, cl, opts)
	if err != nil {
		return nil, err
	}
	out := new(T)
	if len(body) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return nil, &APIError{Status: meta.StatusCode, Message: "invalid JSON in the response: " + err.Error(), RequestID: meta.RequestID, Body: body, IdempotencyKey: meta.IdempotencyKey, unreadable: true}
		}
	}
	if s, ok := any(out).(responseSetter); ok {
		s.setResponse(meta, body)
	}
	return out, nil
}

// dryRun is the body of params with dry_run set. Members keep the bytes they were encoded to: decoded
// into any, an integer above 2^53 would change.
func dryRun(params any) (map[string]json.RawMessage, error) {
	b, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	m := map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	m["dry_run"] = json.RawMessage("true")
	return m, nil
}

func withStream(params any) (map[string]json.RawMessage, error) {
	m, err := dryRun(params)
	if err != nil {
		return nil, err
	}
	delete(m, "dry_run")
	m["stream"] = json.RawMessage("true")
	return m, nil
}

func pathID(id string) (string, error) {
	if id == "" {
		return "", errors.New("vber: an id is required")
	}
	return url.PathEscape(id), nil
}
