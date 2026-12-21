// Package api is the CLI's client of the public /v1 API. It speaks only the public contract
// (api/openapi.yaml): responses are decoded into the declared public types or passed through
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
	// MaxRetries bounds automatic retries of safe requests (rate limits, 503, connection errors).
	MaxRetries int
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
		sleep: sleepCtx, MaxRetries: 2,
	}, nil
}

// DefaultHTTPClient has connection and header timeouts but no overall timeout (streams and
// downloads may legitimately run for a long time; contexts bound them instead).
func DefaultHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone() //nolint:forcetypeassert // the stdlib default is always *http.Transport
	tr.ResponseHeaderTimeout = 90 * time.Second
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
	resp, err := c.send(ctx, r)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		// The API answered, so the request reached it; only the answer was lost.
		if ctx.Err() != nil {
			return nil, unanswered(r, true, c.base.Host, ctx.Err())
		}
		return nil, unanswered(r, true, c.base.Host, &NetworkError{Err: err, Host: c.base.Host, Sent: true})
	}
	res := &Response{Status: resp.StatusCode, Header: resp.Header, RequestID: resp.Header.Get("X-Request-Id"), Cost: resp.Header.Get("X-Cost"), Body: body}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return res, decodeError(resp, body)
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
	resp, err := c.send(ctx, r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, decodeError(resp, body)
	}
	return resp, nil
}

func (c *Client) send(ctx context.Context, r Request) (*http.Response, error) {
	var payload []byte
	var raw io.Reader
	switch b := r.Body.(type) {
	case nil:
	case io.Reader:
		raw = b
	default:
		var err error
		if payload, err = json.Marshal(b); err != nil {
			return nil, fmt.Errorf("encoding request: %w", err)
		}
	}
	retryable := raw == nil && (r.Method == http.MethodGet || r.Idempotent)
	// sent records whether any attempt wrote the whole request: after that, a failure without an
	// answer may still have run (and been charged) on the API side.
	var sent atomic.Bool
	tctx := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteRequest: func(i httptrace.WroteRequestInfo) {
		if i.Err == nil {
			sent.Store(true)
		}
	}})
	for attempt := 0; ; attempt++ {
		req, err := c.newRequest(tctx, r, payload, raw)
		if err != nil {
			return nil, err
		}
		start := time.Now()
		c.debugf("→ %s %s", r.Method, req.URL.Redacted())
		resp, err := c.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, unanswered(r, sent.Load(), c.base.Host, ctx.Err())
			}
			c.debugf("← %s (%s)", err, time.Since(start).Round(time.Millisecond))
			if retryable && attempt < c.MaxRetries {
				if serr := c.sleep(ctx, backoff(attempt, 0)); serr != nil {
					return nil, unanswered(r, sent.Load(), c.base.Host, serr)
				}
				continue
			}
			return nil, unanswered(r, sent.Load(), c.base.Host, &NetworkError{Err: err, Host: c.base.Host, Sent: sent.Load()})
		}
		c.debugf("← %d %s (%s)", resp.StatusCode, resp.Header.Get("X-Request-Id"), time.Since(start).Round(time.Millisecond))
		if retryable && attempt < c.MaxRetries && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable) {
			wait := retryAfter(resp)
			if wait <= 30*time.Second && !unavailablePool(resp) {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
				_ = resp.Body.Close()
				if serr := c.sleep(ctx, backoff(attempt, wait)); serr != nil {
					return nil, unanswered(r, sent.Load(), c.base.Host, serr)
				}
				continue
			}
		}
		return resp, nil
	}
}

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

// unavailablePool reports a 429 concurrency_limit_exceeded whose limit is 0 — a pool's (the model is
// not available to the account) or the API key's own (it may start nothing) — so a retry cannot
// succeed. The body is read and put back.
func unavailablePool(resp *http.Response) bool {
	if resp.StatusCode != http.StatusTooManyRequests {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return false
	}
	var env struct {
		Error *struct {
			Code    string        `json:"code"`
			Details *ErrorDetails `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &env) != nil || env.Error == nil || env.Error.Code != "concurrency_limit_exceeded" || env.Error.Details == nil {
		return false
	}
	return env.Error.Details.Limit != nil && *env.Error.Details.Limit == 0
}

func retryAfter(resp *http.Response) time.Duration {
	if s := resp.Header.Get("Retry-After"); s != "" {
		var n int
		if _, err := fmt.Sscanf(s, "%d", &n); err == nil && n >= 0 {
			return time.Duration(n) * time.Second
		}
	}
	return 0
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
	if e.Sent {
		return fmt.Sprintf("the connection to %s closed without a complete answer: %v", e.Host, rootCause(e.Err))
	}
	return fmt.Sprintf("could not reach %s: %v", e.Host, rootCause(e.Err))
}

func (e *NetworkError) Unwrap() error { return e.Err }

// UnansweredError wraps the failure of a billable request (a POST carrying an Idempotency-Key)
// that ended without an answer: a network failure or an interruption. When Sent, the API may have
// received it and run it; repeating it under IdempotencyKey returns that first result instead of
// running (and charging) it again. Err keeps its own meaning (a *NetworkError, context.Canceled…).
type UnansweredError struct {
	Err            error
	IdempotencyKey string
	Sent           bool
	Host           string
}

func (e *UnansweredError) Error() string { return e.Err.Error() }

func (e *UnansweredError) Unwrap() error { return e.Err }

// unanswered wraps err for a keyed POST and returns it unchanged otherwise.
func unanswered(r Request, sent bool, host string, err error) error {
	key := ""
	if r.Header != nil {
		key = r.Header.Get("Idempotency-Key")
	}
	if r.Method != http.MethodPost || key == "" || err == nil {
		return err
	}
	return &UnansweredError{Err: err, IdempotencyKey: key, Sent: sent, Host: host}
}

func rootCause(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
