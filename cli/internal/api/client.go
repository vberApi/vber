// Package api is the CLI's client of the public /v1 API. It speaks only the public contract
// (https://www.vber.ai/openapi.json): responses are decoded into the declared public types or passed through
// verbatim for --json output.
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// Client talks to one base URL with one (optional) API key.
type Client struct {
	base      *url.URL
	key       string
	http      *http.Client
	userAgent string
	debug     io.Writer
	// sleep is replaceable in tests.
	sleep func(context.Context, time.Duration) error
	// MaxRetries bounds automatic retries of safe requests (rate limits, 503, connection errors,
	// timeouts). A request still running under the same Idempotency-Key is waited for apart from
	// them, for inProgressWait; 0 turns both off.
	MaxRetries int
	// readTimeout and runTimeout bound one attempt: runTimeout that of a billable request, whose
	// answer may take as long as the model does, readTimeout every other. runTimeout is well past
	// the API's own limit on a synchronous call (10 minutes), since this clock starts earlier
	// (connect, upload, admission): the API's 504 then arrives instead of an abandoned attempt
	// whose retry under the same key is refused with 409 request_in_progress.
	readTimeout, runTimeout time.Duration
}

// Options configure a Client.
type Options struct {
	BaseURL   string
	APIKey    string
	HTTP      *http.Client
	UserAgent string
	Debug     io.Writer
	// AllowInsecure permits sending the key over plain HTTP to a non-loopback host.
	AllowInsecure bool
}

// ErrInsecureBaseURL refuses to send a key in clear text over the network.
var ErrInsecureBaseURL = errors.New("refusing to send an API key over plain HTTP to a non-local host")

// New validates the base URL and returns a client.
func New(o Options) (*Client, error) {
	u, err := ParseBaseURL(o.BaseURL)
	if err != nil {
		return nil, err
	}
	if o.APIKey != "" && u.Scheme == "http" && !IsLoopbackHost(u.Hostname()) && !o.AllowInsecure {
		return nil, fmt.Errorf("%w (%s); use https", ErrInsecureBaseURL, u.Host)
	}
	hc := o.HTTP
	if hc == nil {
		hc = DefaultHTTPClient()
	}
	return &Client{
		base: u, key: o.APIKey, http: hc, userAgent: o.UserAgent, debug: o.Debug,
		sleep: sleepCtx, MaxRetries: 2, readTimeout: 90 * time.Second, runTimeout: 12 * time.Minute,
	}, nil
}

// DefaultHTTPClient has connection timeouts but none for the answer: the client bounds each attempt
// by what the request does, and streams may legitimately run for a long time.
func DefaultHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the stdlib default is always *http.Transport
	tr.TLSHandshakeTimeout = 15 * time.Second
	return &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			// Never forward the key to another host (the stdlib already drops it across domains;
			// this also covers a downgrade to http on the same host).
			if len(via) > 0 && (req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme) {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
}

// ParseBaseURL accepts "https://host[:port][/prefix]" (a trailing /v1 is tolerated and removed).
func ParseBaseURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("invalid base URL %q: expected https://host", raw)
	}
	if u.User != nil {
		return nil, fmt.Errorf("invalid base URL %q: credentials in the URL are not allowed", u.Redacted())
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/v1")
	u.RawQuery, u.Fragment = "", ""
	return u, nil
}

// Origin returns the origin of a base URL, scheme://host[:port], lower-cased and without a default
// port: the unit a stored key is bound to (two base URLs on one origin share a key).
func Origin(raw string) (string, error) {
	u, err := ParseBaseURL(raw)
	if err != nil {
		return "", err
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host, nil
}

// IsLoopbackHost reports whether host names this machine.
func IsLoopbackHost(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// BaseURL returns the configured base URL.
func (c *Client) BaseURL() string { return c.base.String() }

// Scope identifies the API and the key this client uses, for local caches of account-owned
// objects (uploaded files): a one-way digest, so the cache never holds the key or a value that
// could stand in for it.
func (c *Client) Scope() string {
	origin, _ := Origin(c.base.String())
	sum := sha256.Sum256([]byte("vber-cli scope v1\x00" + origin + "\x00" + c.key))
	return hex.EncodeToString(sum[:16])
}

// Host is the host[:port] of the base URL.
func (c *Client) Host() string { return c.base.Host }

// HasKey reports whether requests are authenticated.
func (c *Client) HasKey() bool { return c.key != "" }

// Response describes a completed call.
type Response struct {
	Status    int
	Header    http.Header
	RequestID string
	Cost      string
	Body      []byte
}

// Request is one API call.
type Request struct {
	Method  string
	Path    string
	Query   url.Values
	Body    any // JSON-encoded unless it is an io.Reader with ContentType set
	Header  http.Header
	Content string // Content-Type for a raw body
	// Idempotent marks a POST as safe to retry (it carries an Idempotency-Key).
	Idempotent bool
	// DryRun marks a request that only prices: it carries a key like the real one but charges nothing.
	DryRun bool
}

// billable reports whether the request can be charged: a POST under an Idempotency-Key that is not
// a dry run.
func (r Request) billable() bool {
	return r.Method == http.MethodPost && r.Header.Get("Idempotency-Key") != "" && !r.DryRun
}

// NewIdempotencyKey returns a random UUIDv4-shaped key.
func NewIdempotencyKey() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// Do runs the request, retries what is safe to retry and decodes a JSON success body into out
// (when non-nil). Errors are *Error for API answers.
func (c *Client) Do(ctx context.Context, r Request, out any) (*Response, error) {
	resp, lost, err := c.send(ctx, r, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err // never: send has read the whole body
	}
	res := &Response{Status: resp.StatusCode, Header: resp.Header, RequestID: resp.Header.Get("X-Request-Id"), Cost: resp.Header.Get("X-Cost"), Body: body}
	if !success(resp) {
		return res, c.refused(r, lost, decodeError(resp, body))
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return res, fmt.Errorf("unexpected response from %s: %w", r.Path, err)
		}
	}
	return res, nil
}

// Open runs the request and returns the live response for streaming or binary bodies. The caller
// closes the body. Non-2xx answers are returned as *Error with the body already consumed.
func (c *Client) Open(ctx context.Context, r Request) (*http.Response, error) {
	resp, lost, err := c.send(ctx, r, true)
	if err != nil {
		return nil, err
	}
	if !success(resp) {
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return nil, c.refused(r, lost, decodeError(resp, body))
	}
	return resp, nil
}

func success(resp *http.Response) bool { return resp.StatusCode >= 200 && resp.StatusCode <= 299 }

// send runs the request with its retries. The body of the response has been read in full, except
// that of a success when stream is set. lost reports that an earlier attempt was written in full
// and never answered, or is still running: it may have run, whatever this answer says.
func (c *Client) send(ctx context.Context, r Request, stream bool) (resp *http.Response, lost bool, err error) {
	var payload []byte
	var raw io.Reader
	switch b := r.Body.(type) {
	case nil:
	case io.Reader:
		raw = b
	default:
		if payload, err = json.Marshal(b); err != nil {
			return nil, false, fmt.Errorf("encoding request: %w", err)
		}
	}
	retryable := raw == nil && (r.Method == http.MethodGet || r.Idempotent)
	timeout := c.readTimeout
	if r.billable() {
		timeout = c.runTimeout
	}
	// sent records whether the attempt wrote the whole request: after that, a failure without an
	// answer may still have run (and been charged) on the API side.
	var sent atomic.Bool
	tctx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteRequest: func(i httptrace.WroteRequestInfo) {
		if i.Err == nil {
			sent.Store(true)
		}
	}})
	// How often, and for how long in all, this call has waited for its first attempt to finish.
	var busy int
	var waited time.Duration
	for attempt := 0; ; attempt++ {
		req, err := c.newRequest(tctx, r, payload, raw)
		if err != nil {
			return nil, lost, err
		}
		start := time.Now()
		c.debugf("→ %s %s", r.Method, req.URL.Redacted())
		sent.Store(false)
		resp, err := c.attempt(req, timeout, stream)
		var wait time.Duration
		if err != nil {
			lost = lost || sent.Load()
			if ctx.Err() != nil {
				return nil, lost, unanswered(r, lost, c.base.Host, ctx.Err())
			}
			c.debugf("← %s (%s)", err, time.Since(start).Round(time.Millisecond))
			if !retryable || attempt >= c.MaxRetries {
				return nil, lost, unanswered(r, lost, c.base.Host, &NetworkError{Err: err, Host: c.base.Host, Sent: lost})
			}
		} else {
			c.debugf("← %d %s (%s)", resp.StatusCode, resp.Header.Get("X-Request-Id"), time.Since(start).Round(time.Millisecond))
			var again bool
			var running bool
			wait, again, running = retryAnswer(resp)
			// The API has this request and is running it: an interruption from here on must name the key.
			lost = lost || running
			if running && retryable && c.MaxRetries > 0 {
				// Giving up here loses the result of the first attempt; a rerun under a new key would
				// pay for it twice.
				pause := wait // the API says when to ask again
				if pause <= 0 {
					pause = backoff(min(busy, 4), 0)
				}
				if wait > maxRetryWait || waited+pause > inProgressWait {
					return resp, lost, nil
				}
				if serr := c.sleep(ctx, pause); serr != nil {
					return nil, lost, unanswered(r, lost, c.base.Host, serr)
				}
				waited += pause
				busy++
				attempt--
				continue
			}
			if !again || !retryable || attempt >= c.MaxRetries || wait > maxRetryWait {
				return resp, lost, nil
			}
		}
		if serr := c.sleep(ctx, backoff(attempt, wait)); serr != nil {
			return nil, lost, unanswered(r, lost, c.base.Host, serr)
		}
	}
}

// attempt runs one attempt of a request, bounded by timeout: until the whole answer has been read
// or, for the success of a stream, until its headers arrived.
func (c *Client) attempt(req *http.Request, timeout time.Duration, stream bool) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	expired := &timeoutError{after: timeout}
	timer := time.AfterFunc(timeout, func() { cancel(expired) })
	fail := func(err error) (*http.Response, error) {
		timer.Stop()
		if errors.Is(context.Cause(ctx), expired) {
			err = expired
		}
		cancel(nil)
		return nil, err
	}
	resp, err := c.http.Do(req.WithContext(ctx))
	if err != nil {
		return fail(err)
	}
	if stream && success(resp) {
		if !timer.Stop() {
			_ = resp.Body.Close()
			return fail(expired)
		}
		resp.Body = &streamBody{ReadCloser: resp.Body, release: func() { cancel(nil) }}
		return resp, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	_ = resp.Body.Close()
	if err != nil {
		return fail(err)
	}
	timer.Stop()
	cancel(nil)
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp, nil
}

// streamBody releases the attempt's context when the caller closes the stream.
type streamBody struct {
	io.ReadCloser
	release func()
}

func (b *streamBody) Close() error {
	defer b.release()
	return b.ReadCloser.Close()
}

// timeoutError: an attempt got no complete answer in time.
type timeoutError struct{ after time.Duration }

func (e *timeoutError) Error() string { return "no complete answer within " + e.limit() }

// limit is the time allowed, "10m" rather than "10m0s".
func (e *timeoutError) limit() string {
	d := e.after.String()
	if strings.HasSuffix(d, "m0s") {
		return strings.TrimSuffix(d, "0s")
	}
	return d
}

func (e *timeoutError) Timeout() bool { return true }

func (c *Client) newRequest(ctx context.Context, r Request, payload []byte, raw io.Reader) (*http.Request, error) {
	u := *c.base
	u.Path = strings.TrimRight(c.base.Path, "/") + r.Path
	if len(r.Query) > 0 {
		u.RawQuery = r.Query.Encode()
	}
	var body io.Reader
	switch {
	case raw != nil:
		body = raw
	case payload != nil:
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
	if err != nil {
		return nil, err
	}
	for k, vs := range r.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	switch {
	case raw != nil && r.Content != "":
		req.Header.Set("Content-Type", r.Content)
	case payload != nil:
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	if c.key != "" {
		req.Header.Set("Authorization", "Bearer "+c.key)
	}
	return req, nil
}

func (c *Client) debugf(format string, args ...any) {
	if c.debug != nil {
		fmt.Fprintf(c.debug, "  "+format+"\n", args...)
	}
}

// maxRetryWait is the longest Retry-After an automatic retry waits for; a longer one is reported.
const maxRetryWait = 30 * time.Second

// inProgressWait is how long one call goes on repeating a request whose first attempt is still
// running: the API's own limit on a synchronous call, after which that attempt has ended either way.
const inProgressWait = 10 * time.Minute

// retryAnswer reports whether an answer is worth repeating the same request for, and how long it
// asks to wait: a rate limit, 503, and the 409 of a request still running under this
// Idempotency-Key. Not a 429 concurrency_limit_exceeded whose limit is 0 — a pool's (the model is
// not available to the account) or the API key's own (it may start nothing) — since waiting does
// not change that. running is that 409. The body is read and put back.
func retryAnswer(resp *http.Response) (wait time.Duration, again, running bool) {
	switch resp.StatusCode {
	case http.StatusConflict, http.StatusTooManyRequests, http.StatusServiceUnavailable:
	default:
		return 0, false, false
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body = io.NopCloser(bytes.NewReader(body))
	e := decodeError(resp, body)
	if resp.StatusCode == http.StatusConflict {
		return e.RetryAfter, e.InProgress(), e.InProgress()
	}
	return e.RetryAfter, !e.ZeroLimit(), false
}

func backoff(attempt int, floor time.Duration) time.Duration {
	d := time.Duration(500*(1<<attempt)) * time.Millisecond
	if floor > d {
		return floor
	}
	return d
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

// NetworkError means the API could not be reached, or the connection failed before its answer
// arrived.
type NetworkError struct {
	Err  error
	Host string
	// Sent: the whole request was written on some attempt, so the API may have received it (the
	// connection broke or timed out while waiting for the answer). False: it never got that far
	// (connection refused, DNS, TLS…).
	Sent bool
}

func (e *NetworkError) Error() string {
	var te *timeoutError
	switch {
	case e.Sent && errors.As(e.Err, &te):
		return fmt.Sprintf("no complete answer from %s within %s", e.Host, te.limit())
	case e.Sent:
		return fmt.Sprintf("the connection to %s closed without a complete answer: %v", e.Host, rootCause(e.Err))
	}
	return fmt.Sprintf("could not reach %s: %v", e.Host, rootCause(e.Err))
}

func (e *NetworkError) Unwrap() error { return e.Err }

// UnansweredError wraps the failure of a billable request (a POST carrying an Idempotency-Key)
// that ended without a known outcome: a network failure, an interruption, a server error, or a
// first attempt still running. When Sent, the API may have received it and run it; repeating it
// under IdempotencyKey returns that first result instead of running (and charging) it again. Err
// keeps its own meaning (a *NetworkError, an *Error, context.Canceled…).
type UnansweredError struct {
	Err            error
	IdempotencyKey string
	Sent           bool
	Host           string
}

func (e *UnansweredError) Error() string { return e.Err.Error() }

func (e *UnansweredError) Unwrap() error { return e.Err }

// unanswered wraps err for a billable request and returns it unchanged otherwise.
func unanswered(r Request, sent bool, host string, err error) error {
	if !r.billable() || err == nil {
		return err
	}
	return &UnansweredError{Err: err, IdempotencyKey: r.Header.Get("Idempotency-Key"), Sent: sent, Host: host}
}

// refused is the error of a non-2xx answer: with the key, for a billable request whose outcome it
// leaves open. Those are a server error that was not charged (a charged one is final for its key),
// a first attempt that is still running, and a refusal that says nothing about an earlier attempt
// that was lost.
func (c *Client) refused(r Request, lost bool, e *Error) error {
	open := e.Status >= 500 || e.Status == http.StatusRequestTimeout || e.Code == codeInProgress
	switch e.Status {
	case http.StatusPaymentRequired, http.StatusConflict, http.StatusTooManyRequests:
		open = open || lost
	}
	if !open || strings.Trim(e.Cost, "0.") != "" {
		return e
	}
	return unanswered(r, true, c.base.Host, e)
}

func rootCause(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
