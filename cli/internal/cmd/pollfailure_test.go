package cmd

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.vber.ai/cli/internal/exitcode"
)

const createdTask = "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA" // the ID the fake gives every new task

func drop(w http.ResponseWriter) {
	if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = conn.Close()
	}
}

// A poll that fails for a passing reason says nothing about the task: the wait goes on. Before, one
// 500 ended `run video` with exit 11 and no task ID, and a rerun paid for a second task.
func TestWaitSurvivesFailingPolls(t *testing.T) {
	failures := map[string]func(http.ResponseWriter){
		"500": func(w http.ResponseWriter) { apiErr(w, 500, "api_error", "internal_error", "Internal error.") },
		"502": func(w http.ResponseWriter) { w.WriteHeader(http.StatusBadGateway) },
		"408": func(w http.ResponseWriter) { w.WriteHeader(http.StatusRequestTimeout) },
		"429": func(w http.ResponseWriter) {
			apiErr(w, 429, "rate_limit_error", "rate_limit_exceeded", "Too many requests.")
		},
		"dropped": drop,
	}
	commands := map[string][]string{
		"run video":  {"run", "video", "clip-1", "fox", "--json"},
		"run image":  {"run", "upscale", "img-up", "--image-url", "https://x.test/a.png", "--json"}, // an image model served as a task
		"tasks wait": {"tasks", "wait", createdTask, "--json"},
	}
	for name, fail := range failures {
		for cmd, args := range commands {
			t.Run(cmd+" "+name, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t).loggedIn()
				// Four in a row outlast the client's own retries (three attempts).
				h.api.failPoll = func(w http.ResponseWriter, n int) bool {
					if n > 4 {
						return false
					}
					fail(w)
					return true
				}
				r := h.run(args...)
				if r.code != 0 || mustJSON(t, r.stdout)["status"] != "succeeded" || r.stderr != "" {
					t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
				}
			})
		}
	}
}

func TestEndedWaitNamesTheTask(t *testing.T) {
	failWith := func(status int, typ, code string) func(http.ResponseWriter, int) bool {
		return func(w http.ResponseWriter, _ int) bool {
			apiErr(w, status, typ, code, "No.")
			return true
		}
	}
	cases := []struct {
		name  string
		fail  func(http.ResponseWriter, int) bool
		exit  int
		polls int // 0: any number
	}{
		{"server error for too long", failWith(500, "api_error", "internal_error"), exitcode.Server, 0},
		{"no connection for too long", func(w http.ResponseWriter, _ int) bool { drop(w); return true }, exitcode.Network, 0},
		{"key revoked", failWith(401, "authentication_error", "revoked_api_key"), exitcode.Auth, 1},
		{"not found", failWith(404, "not_found_error", "resource_not_found"), exitcode.NotFound, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t).loggedIn()
			h.api.failPoll = c.fail
			h.patience = 50 * time.Millisecond
			h.now = time.Now
			j := h.run("run", "video", "clip-1", "fox", "--idempotency-key", "k-poll", "--json")
			e := mustJSON(t, j.stderr)["error"].(map[string]any)
			hint, _ := e["hint"].(string)
			if j.code != c.exit || e["task_id"] != createdTask || e["idempotency_key"] != "k-poll" || !strings.Contains(hint, "vber tasks wait "+createdTask) {
				t.Fatalf("run --json: exit %d %s", j.code, j.stderr)
			}
			if n := h.api.countOf("GET", "/v1/tasks/"+createdTask); c.polls > 0 && n != c.polls {
				t.Fatalf("a lasting refusal ends the wait at once, got %d polls", n)
			}
			r := h.run("run", "video", "clip-1", "fox")
			if r.code != c.exit || !strings.Contains(r.stderr, "vber tasks wait "+createdTask) {
				t.Fatalf("run: exit %d %s", r.code, r.stderr)
			}
			w := h.run("tasks", "wait", createdTask, "--json")
			if e := mustJSON(t, w.stderr)["error"].(map[string]any); w.code != c.exit || e["task_id"] != createdTask {
				t.Fatalf("tasks wait: exit %d %s", w.code, w.stderr)
			}
		})
	}
	// A mistyped ID is not worth waiting for again.
	h := newHarness(t).loggedIn()
	if r := h.run("tasks", "wait", "bogus"); r.code != exitcode.NotFound || strings.Contains(r.stderr, "vber tasks wait") {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
}

// --timeout still bounds a wait whose polls all fail, with its own error.
func TestWaitTimeoutWhilePollsFail(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.now = time.Now
	h.api.failPoll = func(w http.ResponseWriter, _ int) bool {
		w.Header().Set("Retry-After", "60")
		apiErr(w, 503, "api_error", "service_unavailable", "Unavailable.")
		return true
	}
	start := time.Now()
	r := h.run("run", "video", "clip-1", "fox", "--timeout", "1s", "--json")
	e := mustJSON(t, r.stderr)["error"].(map[string]any)
	if r.code != exitcode.WaitTimeout || e["task_id"] != createdTask || time.Since(start) > 10*time.Second {
		t.Fatalf("exit %d after %s: %s", r.code, time.Since(start), r.stderr)
	}
}

// roundTripFunc is an http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Regression: a poll that failed with a network timeout (a dial or DNS timeout, which matches
// context.DeadlineExceeded) was taken for --timeout and ended the wait at once with exit 14. Only
// the wait's own deadline ends it; such a timeout is a passing failure like a dropped connection.
func TestWaitSurvivesNetworkTimeouts(t *testing.T) {
	// What a dial that timed out returns: net's i/o timeout, which is also a DeadlineExceeded.
	timedOut := &net.OpError{Op: "dial", Net: "tcp", Err: fmt.Errorf("i/o timeout: %w", context.DeadlineExceeded)}
	if !errors.Is(timedOut, context.DeadlineExceeded) {
		t.Fatal("the simulated timeout must match context.DeadlineExceeded, like net's own")
	}
	for name, args := range map[string][]string{
		"run video":  {"run", "video", "clip-1", "fox", "--timeout", "10m", "--json"},
		"tasks wait": {"tasks", "wait", createdTask, "--timeout", "10m", "--json"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t).loggedIn()
			h.now = time.Now
			var polls atomic.Int32
			h.transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				// The first poll fails in all three of the client's attempts.
				if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/tasks/") && polls.Add(1) <= 3 {
					return nil, timedOut
				}
				return http.DefaultTransport.RoundTrip(r)
			})
			start := time.Now()
			r := h.run(args...)
			if r.code != 0 || mustJSON(t, r.stdout)["status"] != "succeeded" || r.stderr != "" {
				t.Fatalf("exit %d after %s\n%s\n%s", r.code, time.Since(start), r.stdout, r.stderr)
			}
			if n := polls.Load(); n <= 3 {
				t.Fatalf("the wait ended after the failed poll (%d requests)", n)
			}
		})
	}
}

// A billable request that ends without a known outcome names its key and how to use it.
func TestOpenOutcomeNamesTheKey(t *testing.T) {
	cases := []struct {
		status    int
		typ, code string
		exit      int
		hint      string
	}{
		{409, "conflict_error", "request_in_progress", exitcode.Conflict, "wait for it to finish, then rerun the same command with --idempotency-key "},
		{500, "api_error", "internal_error", exitcode.Server, "rerun the same command with --idempotency-key "},
		{504, "api_error", "timeout", exitcode.Server, "rerun the same command with --idempotency-key "},
	}
	for _, c := range cases {
		for kind, args := range map[string][]string{
			"image":       {"run", "image", "pic-1", "a fox"},
			"video":       {"run", "video", "clip-1", "a fox"},
			"chat":        {"run", "chat", "talk-1", "hi", "--no-stream"},
			"chat stream": {"run", "chat", "talk-1", "hi"},
		} {
			t.Run(c.code+" "+kind, func(t *testing.T) {
				t.Parallel()
				h := newHarness(t).loggedIn()
				keys := make(chan string, 16)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodPost {
						h.api.serve(w, r)
						return
					}
					_, _ = io.Copy(io.Discard, r.Body)
					keys <- r.Header.Get("Idempotency-Key")
					if c.status == http.StatusConflict {
						w.Header().Set("Retry-After", "31") // longer than the CLI waits for: reported at once
					}
					apiErr(w, c.status, c.typ, c.code, "No.")
				}))
				t.Cleanup(srv.Close)
				h.env["VBER_BASE_URL"] = srv.URL
				r := h.run(args...)
				key := <-keys
				if r.code != c.exit || key == "" || !strings.Contains(r.stderr, c.hint+key) {
					t.Fatalf("exit %d, sent under %q: %s", r.code, key, r.stderr)
				}
				for len(keys) > 0 {
					if k := <-keys; k != key {
						t.Fatalf("retried under another key: %q then %q", key, k)
					}
				}
				if kind == "chat stream" {
					return
				}
				j := h.run(append(args, "--json")...)
				e := mustJSON(t, j.stderr)["error"].(map[string]any)
				if hint, _ := e["hint"].(string); j.code != c.exit || e["code"] != c.code || e["idempotency_key"] != <-keys || !strings.Contains(hint, "--idempotency-key") {
					t.Fatalf("--json: exit %d %s", j.code, j.stderr)
				}
				// A dry run charges nothing: no key to keep.
				if q := h.run(append(args, "--dry-run")...); strings.Contains(q.stderr, "idempotency-key") {
					t.Fatalf("dry run: %s", q.stderr)
				}
			})
		}
	}
}

// With --json, standard error holds the JSON error and nothing else.
func TestJSONErrorIsAloneOnStderr(t *testing.T) {
	h := newHarness(t).loggedIn()
	p := writeFile(t, t.TempDir(), "first.png", []byte("\x89PNG-json"))
	args := []string{"run", "video", "clip-1", "fox", "--image-url", p, "--max-cost-estimate", "0.001", "--json"}
	for _, step := range []string{"uploaded", "reused"} {
		r := h.run(args...)
		if e, _ := mustJSON(t, r.stderr)["error"].(map[string]any); r.code != exitcode.Billing || e["code"] != "max_cost_estimate_exceeded" || strings.Count(r.stderr, "\n") != 1 {
			t.Fatalf("%s: exit %d %q", step, r.code, r.stderr)
		}
	}
	if n := h.api.countOf("POST", "/v1/files"); n != 1 {
		t.Fatalf("%d uploads", n)
	}
}

func TestInlineImageIsNamedAfterItsBytes(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.api.inlineImage = base64.StdEncoding.EncodeToString([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00"))
	dir := t.TempDir()
	if r := h.run("run", "image", "pic-1", "a fox", "--response-format", "b64_json", "-o", dir); r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "*.jpg")); len(m) != 1 {
		all, _ := filepath.Glob(filepath.Join(dir, "*"))
		t.Fatalf("JPEG bytes saved as %v", all)
	}
	// A name the user chose is kept.
	mine := filepath.Join(dir, "mine.png")
	if r := h.run("run", "image", "pic-1", "a fox", "--response-format", "b64_json", "-o", mine); r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	if m, _ := filepath.Glob(mine); len(m) != 1 {
		t.Fatal("-o mine.png was renamed")
	}
}

func TestCompletionOfModelFlags(t *testing.T) {
	h := newHarness(t).loggedIn()
	for _, typed := range [][]string{{"--resolution="}, {"--resolution", ""}} {
		r := h.run(append([]string{"__complete", "run", "video", "clip-1"}, typed...)...)
		if !strings.HasPrefix(r.stdout, "480p\n720p\n") {
			t.Errorf("%q completes\n%s", typed, r.stdout)
		}
	}
	for _, args := range [][]string{{"__complete", "run", "video", "clip-1", "--"}, {"__complete", "models", "list", "--"}, {"__complete", "run", "chat", "talk-1", "--"}} {
		if r := h.run(args...); !strings.Contains(r.stdout, "--base-url\tAPI base url (") || strings.Contains(r.stdout, "`") {
			t.Errorf("%q shows raw backticks:\n%s", args, r.stdout)
		}
	}
	// --help still names the value.
	if r := h.run("models", "list", "--help"); !strings.Contains(r.stdout, "--base-url url") {
		t.Errorf("help:\n%s", r.stdout)
	}
}
