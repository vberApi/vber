package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testKey = "sk-vb-unit-test-key-0000000000000000000000000"

func newTestClient(t *testing.T, url string) *Client {
	t.Helper()
	c, err := New(Options{BaseURL: url, APIKey: testKey, UserAgent: "test"})
	if err != nil {
		t.Fatal(err)
	}
	c.sleep = func(context.Context, time.Duration) error { return nil }
	return c
}

func TestBaseURLAndInsecureGuard(t *testing.T) {
	u, err := ParseBaseURL("https://api.example.com/v1/")
	if err != nil || u.String() != "https://api.example.com" {
		t.Fatal(u, err)
	}
	for _, bad := range []string{"ftp://x", "api.example.com", "https://user:pw@x.com", ""} {
		if _, err := ParseBaseURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := New(Options{BaseURL: "http://api.example.com", APIKey: testKey}); !errors.Is(err, ErrInsecureBaseURL) {
		t.Fatalf("a key must never travel over plain HTTP to a remote host: %v", err)
	}
	for _, ok := range []string{"http://localhost:7080", "http://127.0.0.1:7080", "http://[::1]:7080", "http://api.localhost"} {
		if _, err := New(Options{BaseURL: ok, APIKey: testKey}); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	if _, err := New(Options{BaseURL: "http://api.example.com", APIKey: testKey, AllowInsecure: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{BaseURL: "http://api.example.com"}); err != nil {
		t.Fatal("anonymous calls may use http:", err)
	}
}

func TestErrorDecodingAndHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testKey || r.Header.Get("User-Agent") != "test" {
			t.Errorf("headers: %v", r.Header)
		}
		w.Header().Set("X-Request-Id", "req_hdr")
		w.Header().Set("Retry-After", "7")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":{"type":"rate_limit_error","code":"concurrency_limit_exceeded","message":"Too many.","details":{"limit":5,"in_use":5}}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	c.MaxRetries = 0
	_, _, err := c.GetAccount(context.Background())
	var ae *Error
	if !errors.As(err, &ae) {
		t.Fatalf("want *Error, got %v", err)
	}
	if ae.Status != 429 || ae.Code != "concurrency_limit_exceeded" || ae.RequestID != "req_hdr" || ae.RetryAfter != 7*time.Second || ae.Details.Limit == nil || *ae.Details.Limit != 5 {
		t.Fatalf("%+v", ae)
	}
}

func TestNonJSONErrorStillTyped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "<html>bad gateway</html>")
	}))
	defer srv.Close()
	_, _, err := newTestClient(t, srv.URL).GetAccount(context.Background())
	var ae *Error
	if !errors.As(err, &ae) || ae.Type != "api_error" || ae.Status != 502 {
		t.Fatalf("%v", err)
	}
}

func TestRetriesOnlyWhatIsSafe(t *testing.T) {
	var gets, posts, idem atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			if gets.Add(1) < 3 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = io.WriteString(w, `{"id":"acct_1"}`)
		case r.Header.Get("Idempotency-Key") != "":
			idem.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			posts.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	if a, _, err := c.GetAccount(context.Background()); err != nil || a.ID != "acct_1" || gets.Load() != 3 {
		t.Fatalf("GET retried until success: %v %d", err, gets.Load())
	}
	_, _ = c.CreateFile(context.Background(), FileCreate{Filename: "x", ContentType: "image/png", Size: 1})
	if posts.Load() != 1 {
		t.Fatalf("a POST without an idempotency key is never retried, got %d attempts", posts.Load())
	}
	_, _ = c.Generate(context.Background(), "/v1/tasks", map[string]any{"model": "m"}, "")
	if idem.Load() != 3 {
		t.Fatalf("an idempotent POST is retried, got %d attempts", idem.Load())
	}
}

func TestRedirectDropsKeyAcrossHosts(t *testing.T) {
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/account", http.StatusFound)
	}))
	defer srv.Close()
	_, _, _ = newTestClient(t, srv.URL).GetAccount(context.Background())
	if leaked.Load() {
		t.Fatal("the API key was forwarded to another host")
	}
}

func TestSSEReader(t *testing.T) {
	in := ": keep-alive\n\ndata: {\"a\":1}\n\nevent: x\ndata: line1\ndata: line2\n\ndata: [DONE]\n\ndata: after\n\n"
	r := NewSSEReader(strings.NewReader(in))
	got := []string{}
	for {
		d, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(d))
	}
	if len(got) != 2 || got[0] != `{"a":1}` || got[1] != "line1\nline2" {
		t.Fatalf("%q", got)
	}
}

func TestUploadFile(t *testing.T) {
	content := bytes.Repeat([]byte("PNGDATA"), 1000)
	sum := sha256.Sum256(content)
	var uploaded []byte
	var polls atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/files":
			var fc FileCreate
			_ = json.NewDecoder(r.Body).Decode(&fc)
			if fc.SHA256 != hex.EncodeToString(sum[:]) || fc.Size != int64(len(content)) || fc.ContentType != "image/png" || fc.Filename != "fox.png" {
				t.Errorf("create: %+v", fc)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "file_1", "status": "pending", "upload": map[string]any{
				"url": srv.URL + "/upload/abc", "method": "PUT", "headers": map[string]string{"Content-Type": "image/png"},
			}})
		case r.Method == http.MethodPut && r.URL.Path == "/upload/abc":
			if r.Header.Get("Authorization") != "" {
				t.Error("the API key must not be sent to the upload URL")
			}
			if r.ContentLength != int64(len(content)) || r.Header.Get("Content-Type") != "image/png" {
				t.Errorf("upload headers: %d %s", r.ContentLength, r.Header.Get("Content-Type"))
			}
			uploaded, _ = io.ReadAll(r.Body)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/files/file_1":
			if polls.Add(1) < 2 {
				_, _ = io.WriteString(w, `{"id":"file_1","status":"pending","url":null}`)
				return
			}
			_, _ = io.WriteString(w, `{"id":"file_1","status":"ready","size":7000,"url":"https://api.example/v1/files/file_1"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "fox.png")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	var last int64
	res, err := newTestClient(t, srv.URL).UploadFile(context.Background(), TransferClient(), path, func(done, _ int64) { last = done })
	if err != nil {
		t.Fatal(err)
	}
	if res.URL != "https://api.example/v1/files/file_1" || !bytes.Equal(uploaded, content) || last != int64(len(content)) {
		t.Fatalf("%+v %d", res, last)
	}
}

// rangeServer serves content with ETag and byte ranges; it can cut a response short once.
func rangeServer(t *testing.T, content []byte, etag *string, cutAt int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	cut := cutAt > 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("ETag", *etag)
		w.Header().Set("Content-Type", "video/mp4")
		start := 0
		if rg := r.Header.Get("Range"); rg != "" && r.Header.Get("If-Range") == *etag {
			start, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", "bytes "+strconv.Itoa(start)+"-"+strconv.Itoa(len(content)-1)+"/"+strconv.Itoa(len(content)))
			w.Header().Set("Content-Length", strconv.Itoa(len(content)-start))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(content)))
		}
		body := content[start:]
		if cut {
			cut = false
			_, _ = w.Write(body[:cutAt])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Fatal("no hijacker")
			}
			conn, _, _ := hj.Hijack()
			_ = conn.Close()
			return
		}
		_, _ = w.Write(body)
	})), &calls
}

func TestDownloadResumesAfterACut(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789"), 10_000)
	etag := `"v1"`
	srv, calls := rangeServer(t, content, &etag, 30_000)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "out.mp4")
	res, err := Download(context.Background(), TransferClient(), srv.URL+"/r/out.mp4", dest, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, content) || !res.Resumed || calls.Load() != 2 {
		t.Fatalf("resumed=%v calls=%d len=%d", res.Resumed, calls.Load(), len(got))
	}
	if _, err := os.Stat(dest + ".part"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the .part file must be gone")
	}
	// A second call keeps the finished file.
	res, err = Download(context.Background(), TransferClient(), srv.URL+"/r/out.mp4", dest, false, nil)
	if err != nil || !res.Skipped {
		t.Fatalf("existing file: %+v %v", res, err)
	}
}

func TestDownloadRestartsWhenTheObjectChanged(t *testing.T) {
	content := bytes.Repeat([]byte("abcdefghij"), 5_000)
	etag := `"v2"`
	srv, _ := rangeServer(t, content, &etag, 0)
	defer srv.Close()
	dir := t.TempDir()
	dest := filepath.Join(dir, "out.mp4")
	// A stale partial download of a different version.
	_ = os.WriteFile(dest+".part", []byte("STALEDATA"), 0o600)
	_ = os.WriteFile(dest+".part.json", []byte(`{"validator":"\"v1\"","total":99}`), 0o600)
	if _, err := Download(context.Background(), TransferClient(), srv.URL+"/x.mp4", dest, false, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, content) {
		t.Fatal("If-Range must restart a changed object instead of splicing it")
	}
}

func TestDownloadExpired(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer srv.Close()
	_, err := Download(context.Background(), TransferClient(), srv.URL+"/x", filepath.Join(t.TempDir(), "x"), false, nil)
	if err == nil || !strings.Contains(err.Error(), "no longer available") {
		t.Fatal(err)
	}
	if _, err := Download(context.Background(), TransferClient(), "file:///etc/passwd", filepath.Join(t.TempDir(), "x"), false, nil); err == nil {
		t.Fatal("non-http URLs must be refused")
	}
}

func TestSafeFilename(t *testing.T) {
	if SafeFilename("../../etc/passwd") != "_.._etc_passwd" && strings.Contains(SafeFilename("../../etc/passwd"), "/") {
		t.Fatal("path separators must be removed")
	}
	if SafeFilename("..") != "file" || SafeFilename("a\x00b") != "a_b" {
		t.Fatal(SafeFilename(".."), SafeFilename("a\x00b"))
	}
}

func TestOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://API.Example.com":          "https://api.example.com",
		"https://api.example.com:443/v1/":  "https://api.example.com",
		"https://api.example.com:8443/x":   "https://api.example.com:8443",
		"http://localhost:80":              "http://localhost",
		"http://127.0.0.1:7080":            "http://127.0.0.1:7080",
		"http://[::1]:7080/v1":             "http://[::1]:7080",
		"HTTPS://api.example.com.evil.dev": "https://api.example.com.evil.dev",
	} {
		if got, err := Origin(in); err != nil || got != want {
			t.Errorf("Origin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if a, _ := Origin("http://api.example.com"); a == "https://api.example.com" {
		t.Error("http and https are different origins")
	}
	if _, err := Origin("ftp://x"); err == nil {
		t.Error("invalid base URLs are rejected")
	}
}

// eofListener reads each request in full and closes the connection without answering: the
// request reached the API, the answer never came. It returns the address and the Idempotency-Key
// of every attempt.
func eofListener(t *testing.T) (string, func() []string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var mu sync.Mutex
	var keys []string
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			req, err := http.ReadRequest(bufio.NewReader(conn))
			if err == nil {
				_, _ = io.Copy(io.Discard, req.Body)
				mu.Lock()
				keys = append(keys, req.Header.Get("Idempotency-Key"))
				mu.Unlock()
			}
			_ = conn.Close()
		}
	}()
	return "http://" + ln.Addr().String(), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), keys...)
	}
}

func TestUnansweredBillableRequestReportsItsKey(t *testing.T) {
	base, keys := eofListener(t)
	c := newTestClient(t, base)
	_, err := c.Generate(context.Background(), "/v1/chat/completions", map[string]any{"model": "m"}, "")
	var ua *UnansweredError
	if !errors.As(err, &ua) {
		t.Fatalf("want *UnansweredError, got %T %v", err, err)
	}
	got := keys()
	if len(got) != 3 || ua.IdempotencyKey == "" {
		t.Fatalf("three attempts under one key, got %v (reported %q)", got, ua.IdempotencyKey)
	}
	for _, k := range got {
		if k != ua.IdempotencyKey {
			t.Fatalf("attempt key %q, reported %q", k, ua.IdempotencyKey)
		}
	}
	var ne *NetworkError
	if !ua.Sent || !errors.As(err, &ne) || !ne.Sent {
		t.Fatalf("the request was written: sent=%v", ua.Sent)
	}
	if msg := err.Error(); strings.Contains(msg, "could not reach") || !strings.Contains(msg, "closed without a complete answer") {
		t.Fatalf("a written request is not 'could not reach': %s", msg)
	}

	// A key the caller chose is the one reported.
	_, err = c.Generate(context.Background(), "/v1/tasks", map[string]any{"model": "m"}, "mine-1")
	if !errors.As(err, &ua) || ua.IdempotencyKey != "mine-1" {
		t.Fatalf("reported key %v", err)
	}
	// Reads and unkeyed POSTs are not wrapped: repeating them never charges.
	if _, _, err := c.GetAccount(context.Background()); errors.As(err, &ua) {
		t.Fatal("a GET is not a billable request")
	}
}

func TestUnreachableRequestWasNotSent(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + ln.Addr().String()
	_ = ln.Close() // nothing listens: connection refused
	c := newTestClient(t, base)
	_, err = c.Generate(context.Background(), "/v1/tasks", map[string]any{"model": "m"}, "k-1")
	var ua *UnansweredError
	var ne *NetworkError
	if !errors.As(err, &ua) || ua.Sent || ua.IdempotencyKey != "k-1" || !errors.As(err, &ne) || ne.Sent {
		t.Fatalf("refused connection: %#v", err)
	}
	if !strings.Contains(err.Error(), "could not reach") {
		t.Fatalf("message %s", err)
	}
}

func TestInterruptedBillableRequestReportsItsKey(t *testing.T) {
	arrived := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(arrived)
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-arrived; cancel() }()
	_, err := c.Generate(ctx, "/v1/tasks", map[string]any{"model": "m"}, "k-2")
	var ua *UnansweredError
	if !errors.Is(err, context.Canceled) || !errors.As(err, &ua) || !ua.Sent || ua.IdempotencyKey != "k-2" {
		t.Fatalf("interrupted after sending: %#v", err)
	}
}

// slowClient bounds reads at 80 ms and billable requests at 5 s.
func slowClient(t *testing.T, url string) *Client {
	c := newTestClient(t, url)
	c.readTimeout, c.runTimeout = 80*time.Millisecond, 5*time.Second
	return c
}

// Regression: every request waited at most 90 s for its headers, so a longer synchronous run was
// abandoned, sent again and refused with 409 request_in_progress.
func TestBillableRequestsOutlastReads(t *testing.T) {
	c, err := New(Options{BaseURL: "https://api.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if tr, ok := c.http.Transport.(*http.Transport); !ok || tr.ResponseHeaderTimeout != 0 || c.runTimeout != 12*time.Minute || c.readTimeout != 90*time.Second {
		t.Fatalf("limits: run %s, read %s", c.runTimeout, c.readTimeout)
	}

	var posts, gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		} else {
			gets.Add(1)
		}
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c = slowClient(t, srv.URL)
	if _, err := c.Generate(context.Background(), "/v1/images/generations", map[string]any{"model": "m"}, ""); err != nil || posts.Load() != 1 {
		t.Fatalf("a slow run: %v after %d requests", err, posts.Load())
	}
	_, _, err = c.GetAccount(context.Background())
	var ne *NetworkError
	if !errors.As(err, &ne) || errors.Is(err, context.Canceled) || gets.Load() != 3 || !strings.Contains(err.Error(), "no complete answer from ") {
		t.Fatalf("a slow read: %v after %d requests", err, gets.Load())
	}
}

// The limit of a stream ends with its headers.
func TestStreamOutlastsItsAttempt(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "one")
		w.(http.Flusher).Flush()
		time.Sleep(250 * time.Millisecond)
		_, _ = io.WriteString(w, "two")
	}))
	defer srv.Close()
	resp, err := slowClient(t, srv.URL).Open(context.Background(), Request{Method: http.MethodGet, Path: "/v1/x"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(resp.Body)
	if cerr := resp.Body.Close(); err != nil || cerr != nil || string(b) != "onetwo" {
		t.Fatalf("%q %v %v", b, err, cerr)
	}
}

func TestInProgressIsRetriedUnderTheSameKey(t *testing.T) {
	var keys []string
	code, until := "request_in_progress", 3
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		if len(keys) < until {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":{"type":"conflict_error","code":"`+code+`","message":"No."}}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	if _, err := c.Generate(context.Background(), "/v1/images/generations", map[string]any{"model": "m"}, "k"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(keys, ",") != "k,k,k" || len(waits) != 2 || waits[0] != 7*time.Second {
		t.Fatalf("keys %v, waits %v", keys, waits)
	}
	// The wait is not part of the retry count; it ends after 10 minutes, and then the key is reported.
	keys, until, waits = nil, 10_000, nil
	_, err := c.Generate(context.Background(), "/v1/images/generations", map[string]any{"model": "m"}, "k")
	var ua *UnansweredError
	var ae *Error
	if !errors.As(err, &ua) || !ua.Sent || ua.IdempotencyKey != "k" || !errors.As(err, &ae) || !ae.InProgress() {
		t.Fatalf("%v after %d requests", err, len(keys))
	}
	var total time.Duration
	for _, w := range waits {
		total += w
	}
	if total <= 590*time.Second || total > 10*time.Minute {
		t.Fatalf("waited %s over %d requests", total, len(keys))
	}
	// Without retries it is reported at once.
	keys, c.MaxRetries = nil, 0
	if _, err := c.Generate(context.Background(), "/v1/images/generations", map[string]any{"model": "m"}, "k"); !errors.As(err, &ua) || len(keys) != 1 {
		t.Fatalf("%v after %d requests", err, len(keys))
	}
	c.MaxRetries = 2
	// Another conflict is an answer, not a wait.
	keys, code = nil, "task_not_cancellable"
	if _, _, err := c.CancelTask(context.Background(), "task_1"); err == nil || len(keys) != 1 {
		t.Fatalf("%v after %d requests", err, len(keys))
	}
}

// Regression: Ctrl-C while the CLI waited for a request that was still running hid its key, although
// the API had just said that it has the request.
func TestInterruptedWhileInProgressNamesTheKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":{"type":"conflict_error","code":"request_in_progress","message":"No."}}`)
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		if waits = append(waits, d); len(waits) == 4 {
			return context.Canceled
		}
		return nil
	}
	_, err := c.Generate(context.Background(), "/v1/images/generations", map[string]any{"model": "m"}, "k")
	var ua *UnansweredError
	if !errors.As(err, &ua) || !ua.Sent || ua.IdempotencyKey != "k" || !errors.Is(err, context.Canceled) {
		t.Fatalf("%#v", err)
	}
	for _, d := range waits { // every wait is the Retry-After the API sent
		if d != time.Second {
			t.Fatalf("waits %v", waits)
		}
	}
}

// A 200 that is not JSON is no result, and it names the key that gets the result.
func TestGenerateRefusesAnAnswerThatIsNotJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>") }))
	defer srv.Close()
	_, err := newTestClient(t, srv.URL).Generate(context.Background(), "/v1/tasks", map[string]any{"model": "m"}, "k")
	var ua *UnansweredError
	if !errors.As(err, &ua) || !ua.Sent || ua.IdempotencyKey != "k" {
		t.Fatalf("%#v", err)
	}
	_, err = newTestClient(t, srv.URL).Generate(context.Background(), "/v1/tasks", map[string]any{"model": "m", "dry_run": true}, "k")
	if err == nil || errors.As(err, &ua) && ua.IdempotencyKey == "" {
		t.Fatalf("dry run: %#v", err)
	}
}

// A connection lost or stalled while the body is read is the same failure as before the headers.
func TestBrokenBodyIsRetried(t *testing.T) {
	for _, status := range []int{200, 500} {
		for _, stall := range []bool{false, true} {
			var keys []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				keys = append(keys, r.Header.Get("Idempotency-Key"))
				if len(keys) == 2 {
					_, _ = io.WriteString(w, `{"id":"ok"}`)
					return
				}
				w.Header().Set("Content-Length", "100")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"id":`)
				w.(http.Flusher).Flush()
				if stall {
					<-r.Context().Done()
				}
			}))
			c := newTestClient(t, srv.URL)
			c.runTimeout = 100 * time.Millisecond
			res, err := c.Generate(context.Background(), "/v1/tasks", map[string]any{"model": "m"}, "k")
			srv.Close()
			if err != nil || string(res.Body) != `{"id":"ok"}` || strings.Join(keys, ",") != "k,k" {
				t.Errorf("status %d, stall %v: %v, keys %v", status, stall, err, keys)
			}
		}
	}
}

// Which refusals leave the outcome of a billable request open.
func TestOpenOutcomes(t *testing.T) {
	cases := []struct {
		name   string
		status int
		cost   string
		lose   bool // the first attempt is delivered and never answered
		dry    bool
		want   bool
	}{
		{name: "server error", status: 500, want: true},
		{name: "gateway timeout", status: 504, want: true},
		{name: "charged failure is final", status: 502, cost: "0.0001"},
		{name: "uncharged failure", status: 502, cost: "0.0000", want: true},
		{name: "dry run", status: 500, dry: true},
		{name: "rate limit", status: 429},
		{name: "rate limit after a lost attempt", status: 429, lose: true, want: true},
		{name: "invalid", status: 400, lose: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			first := true
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if c.lose && first {
					first = false
					if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
						_ = conn.Close()
					}
					return
				}
				if c.cost != "" {
					w.Header().Set("X-Cost", c.cost)
				}
				w.WriteHeader(c.status)
			}))
			defer srv.Close()
			_, err := newTestClient(t, srv.URL).Generate(context.Background(), "/v1/tasks", TaskCreate{Model: "m", DryRun: c.dry}, "k")
			var ae *Error
			var ua *UnansweredError
			if !errors.As(err, &ae) || ae.Status != c.status || errors.As(err, &ua) != c.want {
				t.Fatalf("%#v", err)
			}
		})
	}
}
