package vber

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// stub answers request i with step(w, r, i) and records the requests.
type stub struct {
	*httptest.Server
	mu    sync.Mutex
	calls []*http.Request
}

func newStub(t *testing.T, step func(w http.ResponseWriter, r *http.Request, i int)) *stub {
	t.Helper()
	s := &stub{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		s.mu.Lock()
		i := len(s.calls)
		s.calls = append(s.calls, r)
		s.mu.Unlock()
		step(w, r, i)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *stub) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *stub) header(i int, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[i].Header.Get(name)
}

func (s *stub) client(t *testing.T, opts ...Option) *Client {
	t.Helper()
	c, err := NewClient(append([]Option{WithAPIKey("sk-vb-x"), WithBaseURL(s.URL), WithMaxRetries(0)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// cut sends the headers and half of the body, then drops the connection.
func cut(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body[:len(body)/2])
	w.(http.Flusher).Flush()
	panic(http.ErrAbortHandler)
}

// stall sends the headers and half of the body, then nothing until the client leaves.
func stall(w http.ResponseWriter, r *http.Request, status int, body string) {
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body[:len(body)/2])
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

func fail(w http.ResponseWriter, status int, code, details string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"error":{"type":"t","code":%q,"message":"m","request_id":"req_1","details":%s}}`, code, details)
}

const (
	running = `{"id":"task_1","status":"processing"}`
	done    = `{"id":"task_1","status":"succeeded"}`
)

var quick = WaitOptions{PollInterval: time.Millisecond, MaxPollInterval: time.Millisecond}

func TestWaitSurvivesTransientPolls(t *testing.T) {
	polls := []func(w http.ResponseWriter, r *http.Request){
		func(w http.ResponseWriter, _ *http.Request) { fail(w, 500, "internal_error", "null") },
		func(w http.ResponseWriter, _ *http.Request) { fail(w, 502, "", "null") },
		func(w http.ResponseWriter, _ *http.Request) { fail(w, 408, "", "null") },
		func(w http.ResponseWriter, _ *http.Request) { fail(w, 429, "rate_limit_exceeded", "null") },
		func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		func(w http.ResponseWriter, _ *http.Request) { cut(w, 200, running) },
		func(w http.ResponseWriter, r *http.Request) { stall(w, r, 200, running) },
		func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, done) },
	}
	run := newStub(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if i == 0 {
			_, _ = io.WriteString(w, running)
			return
		}
		polls[i-1](w, r)
	})
	task, err := run.client(t, WithTimeout(200*time.Millisecond)).Tasks.Run(context.Background(), TaskCreateParams{Model: "m"}, quick)
	if err != nil || task.Status != TaskSucceeded || run.count() != len(polls)+1 {
		t.Fatalf("Run: %+v %v after %d calls", task, err, run.count())
	}
	wait := newStub(t, func(w http.ResponseWriter, r *http.Request, i int) { polls[i](w, r) })
	task, err = wait.client(t, WithTimeout(200*time.Millisecond)).Tasks.Wait(context.Background(), "task_1", quick)
	if err != nil || task.Status != TaskSucceeded || wait.count() != len(polls) {
		t.Fatalf("Wait: %+v %v after %d calls", task, err, wait.count())
	}
}

func TestWaitHonoursRetryAfter(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, _ *http.Request, i int) {
		if i == 0 {
			w.Header().Set("Retry-After", "0.3")
			fail(w, 503, "service_unavailable", "null")
			return
		}
		_, _ = io.WriteString(w, done)
	})
	started := time.Now()
	if _, err := s.client(t).Tasks.Wait(context.Background(), "task_1", quick); err != nil || time.Since(started) < 300*time.Millisecond {
		t.Fatalf("%v after %s", err, time.Since(started))
	}
}

func TestWaitEndsAtOnceOnOtherErrors(t *testing.T) {
	for _, c := range []struct {
		status        int
		code, details string
		class         error
	}{
		{400, "invalid_parameter", "null", ErrBadRequest},
		{401, "revoked_api_key", "null", ErrAuthentication},
		{403, "scope_not_allowed", "null", ErrPermissionDenied},
		{404, "resource_not_found", "null", ErrNotFound},
		{429, "concurrency_limit_exceeded", `{"limit":0}`, ErrRateLimit},
	} {
		s := newStub(t, func(w http.ResponseWriter, _ *http.Request, i int) {
			if i == 0 {
				_, _ = io.WriteString(w, running)
				return
			}
			fail(w, c.status, c.code, c.details)
		})
		task, err := s.client(t).Tasks.Run(context.Background(), TaskCreateParams{Model: "m"}, quick)
		var e *APIError
		if !errors.As(err, &e) || !errors.Is(err, c.class) || e.TaskID != "task_1" || !strings.Contains(err.Error(), "task_1") {
			t.Errorf("%d: %v", c.status, err)
		}
		if task == nil || task.ID != "task_1" || s.count() != 2 {
			t.Errorf("%d: task %+v after %d calls", c.status, task, s.count())
		}
	}
}

func TestWaitGivesUpWithoutGoodAnswers(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, _ *http.Request, i int) {
		if i == 0 {
			_, _ = io.WriteString(w, running)
			return
		}
		fail(w, 500, "internal_error", "null")
	})
	c := s.client(t)
	if c.cfg.pollGrace != 5*time.Minute {
		t.Fatalf("grace %s", c.cfg.pollGrace)
	}
	c.cfg.pollGrace = 200 * time.Millisecond
	_, err := c.Tasks.Run(context.Background(), TaskCreateParams{Model: "m"}, quick)
	var e *APIError
	if !errors.As(err, &e) || e.Status != 500 || e.TaskID != "task_1" || s.count() < 3 {
		t.Fatalf("%v after %d calls", err, s.count())
	}

	// A poll that stalls is cut there too, long before its attempt timeout.
	hang := newStub(t, func(w http.ResponseWriter, r *http.Request, _ int) { stall(w, r, 200, running) })
	c = hang.client(t)
	c.cfg.pollGrace = 200 * time.Millisecond
	_, err = c.Tasks.Wait(context.Background(), "task_1", quick)
	var conn *ConnectionError
	if !errors.As(err, &conn) || !errors.Is(err, ErrTimeout) || conn.TaskID != "task_1" || !strings.Contains(err.Error(), "task_1") {
		t.Fatalf("stalled poll: %v", err)
	}
}

func TestWaitTimeoutWhilePollsFail(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, _ *http.Request, _ int) { fail(w, 500, "internal_error", "null") })
	w := quick
	w.MaxWait = 100 * time.Millisecond
	task, err := s.client(t).Tasks.Wait(context.Background(), "task_1", w)
	var late *WaitTimeoutError
	if task != nil || !errors.As(err, &late) || late.TaskID != "task_1" || late.Task.ID != "task_1" || !strings.Contains(err.Error(), "task_1") {
		t.Fatalf("%v %v", task, err)
	}
}

func TestCanceledWaitNamesTheTask(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, _ *http.Request, i int) {
		if i == 0 {
			_, _ = io.WriteString(w, running)
			return
		}
		fail(w, 500, "internal_error", "null")
	})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	started := time.Now()
	task, err := s.client(t).Tasks.Run(ctx, TaskCreateParams{Model: "m"}, WaitOptions{PollInterval: 10 * time.Second})
	var e *WaitCanceledError
	if !errors.As(err, &e) || e.TaskID != "task_1" || task == nil || !strings.Contains(err.Error(), "task_1") {
		t.Fatalf("%v %v", task, err)
	}
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrConnection) || time.Since(started) > 5*time.Second {
		t.Fatalf("%v after %s", err, time.Since(started))
	}
}

func TestCutBodiesAreRetried(t *testing.T) {
	for name, first := range map[string]func(w http.ResponseWriter, r *http.Request){
		"cut":           func(w http.ResponseWriter, _ *http.Request) { cut(w, 200, running) },
		"stalled":       func(w http.ResponseWriter, r *http.Request) { stall(w, r, 200, running) },
		"error cut":     func(w http.ResponseWriter, _ *http.Request) { cut(w, 400, `{"error":{"code":"invalid_json"}}`) },
		"error stalled": func(w http.ResponseWriter, r *http.Request) { stall(w, r, 400, `{"error":{"code":"invalid_json"}}`) },
	} {
		s := newStub(t, func(w http.ResponseWriter, r *http.Request, i int) {
			if i == 0 {
				first(w, r)
				return
			}
			_, _ = io.WriteString(w, running)
		})
		opts := []Option{WithTimeout(200 * time.Millisecond)}
		task, err := s.client(t, append(opts, WithMaxRetries(1))...).Tasks.New(context.Background(), TaskCreateParams{Model: "m"})
		if err != nil || task.ID != "task_1" || s.count() != 2 {
			t.Errorf("%s: %+v %v after %d calls", name, task, err, s.count())
			continue
		}
		if key := s.header(0, "Idempotency-Key"); key == "" || key != s.header(1, "Idempotency-Key") {
			t.Errorf("%s: the retry changed the Idempotency-Key", name)
		}

		always := newStub(t, func(w http.ResponseWriter, r *http.Request, _ int) { first(w, r) })
		_, err = always.client(t, opts...).Tasks.New(context.Background(), TaskCreateParams{Model: "m"})
		if !errors.Is(err, ErrConnection) || errors.Is(err, ErrTimeout) != strings.Contains(name, "stalled") || errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestOwnTimeoutIsNotACancellation(t *testing.T) {
	s := newStub(t, func(_ http.ResponseWriter, r *http.Request, _ int) { <-r.Context().Done() })
	_, err := s.client(t, WithTimeout(50*time.Millisecond)).Account.Get(context.Background())
	if !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		t.Fatalf("own timeout: %v", err)
	}
	// The error body of a refused stream is bounded as well.
	refused := newStub(t, func(w http.ResponseWriter, r *http.Request, _ int) { stall(w, r, 400, `{"error":{}}`) })
	_, err = refused.client(t, WithTimeout(50*time.Millisecond)).Chat.Completions.NewStreaming(context.Background(), ChatCompletionParams{Model: "m"})
	if !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		t.Fatalf("refused stream: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err = s.client(t).Account.Get(ctx); !errors.Is(err, context.Canceled) || errors.Is(err, ErrTimeout) {
		t.Fatalf("caller's cancel: %v", err)
	}
}

func TestCutStreamIsAConnectionError(t *testing.T) {
	s := newStub(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		cut(w, 200, "data: {\"id\":\"c\",\"choices\":[]}\n\n"+strings.Repeat("data: {}\n\n", 3))
	})
	stream, err := s.client(t, WithMaxRetries(2)).Chat.Completions.NewStreaming(context.Background(), ChatCompletionParams{Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	for stream.Next() {
	}
	if !errors.Is(stream.Err(), ErrConnection) || s.count() != 1 {
		t.Fatalf("%v after %d calls", stream.Err(), s.count())
	}
}

func TestCutDownloadLeavesNoPartialFile(t *testing.T) {
	broken := true
	s := newStub(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		if broken {
			cut(w, 200, "the new content of the file")
		}
		_, _ = io.WriteString(w, "new")
	})
	c := s.client(t, WithMaxRetries(2))
	task := &Task{ID: "task_1", Status: TaskSucceeded, Output: map[string]any{"video_url": s.URL + "/v.mp4"}}
	ctx := context.Background()
	dir := t.TempDir()
	existing, link, fresh := filepath.Join(dir, "old.mp4"), filepath.Join(dir, "link.mp4"), filepath.Join(dir, "fresh.mp4")
	if err := os.WriteFile(existing, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(existing, link); err != nil {
		t.Skip(err)
	}
	names := func() int {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	for _, path := range []string{existing, link, fresh} {
		if _, err := c.Tasks.DownloadTo(ctx, task, path); !errors.Is(err, ErrConnection) {
			t.Fatalf("%s: %v", path, err)
		}
	}
	if b, _ := os.ReadFile(existing); string(b) != "old" || names() != 2 || s.count() != 3 {
		t.Fatalf("after cut downloads: %q, %d files, %d calls", b, names(), s.count())
	}
	b, err := c.Tasks.Download(ctx, task, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Bytes(); !errors.Is(err, ErrConnection) {
		t.Fatalf("Bytes: %v", err)
	}

	broken = false
	for _, path := range []string{link, fresh} {
		if n, err := c.Tasks.DownloadTo(ctx, task, path); err != nil || n != 3 {
			t.Fatalf("%s: %d %v", path, n, err)
		}
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced: %v %v", info, err)
	}
	info, _ = os.Stat(existing)
	if b, _ := os.ReadFile(existing); string(b) != "new" || info.Mode().Perm() != 0o640 || names() != 3 {
		t.Fatalf("replaced: %q %s, %d files", b, info.Mode(), names())
	}
	if n, err := c.Tasks.DownloadTo(ctx, task, os.DevNull); err != nil || n != 3 {
		t.Fatalf("a device: %d %v", n, err)
	}
}

func TestAttemptOutlastsPreferWait(t *testing.T) {
	slow := func(w http.ResponseWriter, _ *http.Request, _ int) {
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, done)
	}
	for name, opts := range map[string][]Option{
		"WithTimeout":    {WithTimeout(50 * time.Millisecond)},
		"Client.Timeout": {WithHTTPClient(&http.Client{Timeout: 50 * time.Millisecond})},
	} {
		s := newStub(t, slow)
		if _, err := s.client(t, opts...).Tasks.Run(context.Background(), TaskCreateParams{Model: "m"}, WaitOptions{}); err != nil || s.header(0, "Prefer") != "wait=60" {
			t.Errorf("%s: %v, Prefer %q", name, err, s.header(0, "Prefer"))
		}
	}
	for limit, prefer := range map[time.Duration]string{30 * time.Second: "wait=15", 10 * time.Second: "", 75 * time.Second: "wait=60"} {
		s := newStub(t, slow)
		c := s.client(t, WithHTTPClient(&http.Client{Transport: &http.Transport{ResponseHeaderTimeout: limit}}))
		if _, err := c.Tasks.Run(context.Background(), TaskCreateParams{Model: "m"}, WaitOptions{}); err != nil || s.header(0, "Prefer") != prefer {
			t.Errorf("ResponseHeaderTimeout %s: %v, Prefer %q", limit, err, s.header(0, "Prefer"))
		}
	}
	// A RoundTripper the SDK cannot look into: a wait short enough for any sensible timeout of its own.
	s := newStub(t, slow)
	wrapped := s.client(t, WithHTTPClient(&http.Client{Transport: wrapTransport{http.DefaultTransport}, Timeout: 50 * time.Millisecond}))
	if _, err := wrapped.Tasks.Run(context.Background(), TaskCreateParams{Model: "m"}, WaitOptions{}); err != nil || s.header(0, "Prefer") != "wait=20" {
		t.Errorf("a wrapped RoundTripper: %v, Prefer %q", err, s.header(0, "Prefer"))
	}
}

// wrapTransport is a caller's RoundTripper around another (instrumentation, a proxy).
type wrapTransport struct{ next http.RoundTripper }

func (w wrapTransport) RoundTrip(r *http.Request) (*http.Response, error) { return w.next.RoundTrip(r) }

func TestConnectionErrorNamesOnlyTheHost(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	signed := gone.URL + "/v.mp4?X-Amz-Signature=s3cr3t&X-Amz-Credential=AKIDEXAMPLE"
	task := &Task{ID: "task_1", Status: TaskSucceeded, Output: map[string]any{"video_url": signed}}
	s := newStub(t, func(http.ResponseWriter, *http.Request, int) {})
	_, err := s.client(t).Tasks.Download(context.Background(), task, 0)
	var urlErr *url.Error
	if !errors.Is(err, ErrConnection) || !errors.As(err, &urlErr) {
		t.Fatalf("%T %v", err, err)
	}
	host := strings.TrimPrefix(gone.URL, "http://")
	if msg := err.Error(); strings.Contains(msg, "s3cr3t") || strings.Contains(msg, "AKIDEXAMPLE") || strings.Contains(msg, "?") || !strings.Contains(msg, host) {
		t.Fatalf("the error names more than the host: %s", msg)
	}
}

func TestSaveToALockedDirectoryWritesTheFileInPlace(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	s := newStub(t, func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = io.WriteString(w, "new") })
	task := &Task{ID: "task_1", Status: TaskSucceeded, Output: map[string]any{"video_url": s.URL + "/v.mp4"}}
	dir := t.TempDir()
	target := filepath.Join(dir, "v.mp4")
	if err := os.WriteFile(target, []byte("old content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	c := s.client(t)
	if n, err := c.Tasks.DownloadTo(context.Background(), task, target); err != nil || n != 3 {
		t.Fatalf("%d %v", n, err)
	}
	if b, _ := os.ReadFile(target); string(b) != "new" {
		t.Fatalf("%q", b)
	}
	if _, err := c.Tasks.DownloadTo(context.Background(), task, filepath.Join(dir, "fresh.mp4")); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("a new file in a locked directory: %v", err)
	}
}

func TestRequestStillRunningIsWaitedForOutsideTheRetryCount(t *testing.T) {
	saved := inProgressWait
	inProgressWait = 2 * time.Second
	defer func() { inProgressWait = saved }()
	busy := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":{"type":"conflict_error","code":"request_in_progress","message":"m"}}`)
	}
	// One retry, spent on the lost connection; the two conflicts do not count.
	s := newStub(t, func(w http.ResponseWriter, _ *http.Request, i int) {
		switch i {
		case 0:
			panic(http.ErrAbortHandler)
		case 1, 2:
			busy(w)
		default:
			_, _ = io.WriteString(w, `{"id":"task_1","status":"processing"}`)
		}
	})
	task, err := s.client(t, WithMaxRetries(1)).Tasks.New(context.Background(), TaskCreateParams{Model: "m"})
	if err != nil || task.ID != "task_1" || s.count() != 4 {
		t.Fatalf("%v after %d requests", err, s.count())
	}
	for i := 1; i < 4; i++ {
		if k := s.header(i, "Idempotency-Key"); k == "" || k != s.header(0, "Idempotency-Key") {
			t.Fatalf("request %d under key %q", i, k)
		}
	}
	// The wait ends, and the error names the key; without retries, at once.
	for retries, calls := range map[int]int{1: 3, 0: 1} {
		s := newStub(t, func(w http.ResponseWriter, _ *http.Request, _ int) { busy(w) })
		_, err := s.client(t, WithMaxRetries(retries)).Tasks.New(context.Background(), TaskCreateParams{Model: "m"})
		var e *APIError
		if !errors.As(err, &e) || !errors.Is(err, ErrConflict) || s.count() != calls {
			t.Fatalf("%d retries: %v after %d requests", retries, err, s.count())
		}
		if k := s.header(0, "Idempotency-Key"); e.IdempotencyKey != k || !strings.Contains(err.Error(), k) {
			t.Fatalf("sent under %q: %v", k, err)
		}
	}
}

func TestLostPostNamesItsKey(t *testing.T) {
	s := newStub(t, func(http.ResponseWriter, *http.Request, int) { panic(http.ErrAbortHandler) })
	c := s.client(t)
	_, err := c.Tasks.New(context.Background(), TaskCreateParams{Model: "m"})
	var e *ConnectionError
	if k := s.header(0, "Idempotency-Key"); !errors.As(err, &e) || k == "" || e.IdempotencyKey != k || !strings.Contains(err.Error(), k) {
		t.Fatalf("sent under %q: %v", k, err)
	}
	if _, err := c.Tasks.Get(context.Background(), "task_1"); !errors.As(err, &e) || e.IdempotencyKey != "" {
		t.Fatalf("a GET has no key: %v", err)
	}
}

func TestUnreadableAnswersCarryTheirKey(t *testing.T) {
	const chunk = `data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"}}]}` + "\n\n"
	const failed = `data: {"error":{"type":"api_error","code":"generation_failed","message":"m"}}` + "\n\n"
	chat := func(c *Client) error {
		s, err := c.Chat.Completions.NewStreaming(context.Background(), ChatCompletionParams{Model: "m"})
		if err != nil {
			return err
		}
		defer func() { _ = s.Close() }()
		_, err = s.FinalCompletion()
		return err
	}
	create := func(c *Client) error {
		_, err := c.Tasks.New(context.Background(), TaskCreateParams{Model: "m"})
		return err
	}
	speech := func(c *Client) error {
		b, err := c.Audio.Speech.New(context.Background(), SpeechParams{Model: "m"})
		if err == nil {
			_, err = b.Bytes()
		}
		return err
	}
	// Named in the message where the result is not known; an error event says how the request ended.
	for name, tc := range map[string]struct {
		body  string
		cut   bool
		call  func(*Client) error
		named bool
	}{
		"error event":  {chunk + failed, false, chat, false},
		"malformed":    {chunk + "data: oops\n\n", false, chat, true},
		"ended early":  {chunk, false, chat, true},
		"cut stream":   {chunk, true, chat, true},
		"cut audio":    {"abc", true, speech, true},
		"invalid JSON": {"<html>", false, create, true},
	} {
		s := newStub(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
			_, _ = io.WriteString(w, tc.body)
			if tc.cut {
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			}
		})
		err := tc.call(s.client(t))
		got := ""
		var api *APIError
		var conn *ConnectionError
		if errors.As(err, &api) {
			got = api.IdempotencyKey
		} else if errors.As(err, &conn) {
			got = conn.IdempotencyKey
		}
		if key := s.header(0, "Idempotency-Key"); key == "" || got != key || strings.Contains(err.Error(), key) != tc.named {
			t.Errorf("%s: sent under %q: %v", name, key, err)
		}
	}
}

func TestLargeIntegersAreSentExactly(t *testing.T) {
	const seed = "9007199254740993" // 2^53 + 1
	n, _ := strconv.ParseInt(seed, 10, 64)
	p := ChatCompletionParams{Model: "m", Seed: Ptr(n)}
	extra := p
	extra.Extra = Extra{"x": n}
	withExtra, err := json.Marshal(extra)
	if err != nil || !strings.Contains(string(withExtra), `"seed":`+seed) || !strings.Contains(string(withExtra), `"x":`+seed) {
		t.Errorf("Extra: %s %v", withExtra, err)
	}
	for name, f := range map[string]func(any) (map[string]json.RawMessage, error){"stream": withStream, "dry_run": dryRun} {
		m, err := f(p)
		b, _ := json.Marshal(m)
		if err != nil || !strings.Contains(string(b), `"seed":`+seed) || !strings.Contains(string(b), `"`+name+`":true`) {
			t.Errorf("%s: %s %v", name, b, err)
		}
	}
}
