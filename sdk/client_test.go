package vber_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	vber "go.vber.ai/sdk"
)

var msgs = []vber.ChatMessage{{Role: "user", Content: "hi"}}

func TestEnvironmentAndBaseURL(t *testing.T) {
	t.Setenv("VBER_API_KEY", "sk-vb-from-env")
	t.Setenv("VBER_BASE_URL", "https://gw.example/v1/")
	c, err := vber.NewClient()
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseURL() != "https://gw.example" {
		t.Fatalf("base %q", c.BaseURL())
	}
	t.Setenv("VBER_API_KEY", "")
	if _, err := vber.NewClient(); err == nil || !strings.Contains(err.Error(), "missing API key") {
		t.Fatalf("missing key accepted: %v", err)
	}
	if _, err := vber.NewClient(vber.WithAnonymous()); err != nil {
		t.Fatal(err)
	}
	if _, err := vber.NewClient(vber.WithAPIKey("k"), vber.WithBaseURL("ftp://x")); err == nil {
		t.Fatal("ftp base URL accepted")
	}
}

func TestAnonymousCatalogue(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, fixture(t, "models_list")) })
	c, _ := vber.NewClient(vber.WithAnonymous(), vber.WithBaseURL(s.URL))
	list, err := c.Models.List(context.Background(), vber.ModelListParams{Modality: "video", Locale: "zh-TW"})
	if err != nil || len(list.Data) == 0 {
		t.Fatalf("%v %v", list, err)
	}
	if s.call(0).Header.Get("Authorization") != "" || s.call(0).Query["modality"][0] != "video" {
		t.Fatalf("request %+v", s.call(0))
	}
}

func TestRetiringModel(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if i == 0 {
			write(w, fixture(t, "model_deprecated"))
			return
		}
		write(w, fixture(t, "model_retrieve"))
	})
	c, _ := vber.NewClient(vber.WithAnonymous(), vber.WithBaseURL(s.URL))
	m, err := c.Models.Get(context.Background(), "seedance-1-0-pro-fast", "")
	if err != nil || m.Status != "deprecated" || m.RetiresAt != 1799625600 || m.Replacement != "seedance-2-5" {
		t.Fatalf("%+v %v", m, err)
	}
	// Both are absent for a model that is not being retired.
	if m, err = c.Models.Get(context.Background(), "seedance-1-0-pro-fast", ""); err != nil || m.RetiresAt != 0 || m.Replacement != "" {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestHeadersMetaAndIdempotency(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if r.URL.Path == "/v1/account" {
			write(w, fixture(t, "account"))
			return
		}
		write(w, fixture(t, "chat_completion"))
	})
	c := newClient(t, s, vber.WithHeader("X-Trace", "abc"))
	ctx := context.Background()
	acct, err := c.Account.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h := s.call(0).Header
	if h.Get("Authorization") != "Bearer "+testKey || !strings.HasPrefix(h.Get("User-Agent"), "vber-sdk-go/0.3.0") || h.Get("X-Trace") != "abc" || h.Get("Idempotency-Key") != "" {
		t.Fatalf("headers %v", h)
	}
	if acct.Meta().RequestID != fixture(t, "account").Headers["X-Request-Id"] || acct.Meta().RateLimit.Limit != 3000 || acct.Object != "account" || acct.Meta().Concurrency != nil {
		t.Fatalf("meta %+v", acct.Meta())
	}
	cats := []string{}
	for _, p := range acct.Concurrency.Categories {
		cats = append(cats, p.Category)
		if p.Limit == nil || p.Model != "" {
			t.Fatalf("category pool %+v", p)
		}
	}
	if strings.Join(cats, ",") != "text,image,video,audio,embedding" || acct.Concurrency.WindowDays != 28 || acct.Concurrency.Models == nil {
		t.Fatalf("concurrency %+v", acct.Concurrency)
	}
	var raw map[string]any
	if err := json.Unmarshal(acct.RawJSON(), &raw); err != nil || raw["object"] != "account" {
		t.Fatal("raw JSON kept")
	}
	r, err := c.Chat.Completions.New(ctx, vber.ChatCompletionParams{Model: "dev-chat", Messages: msgs, Temperature: vber.Ptr(0.2), Extra: vber.Extra{"seed_hint": 7}})
	if err != nil {
		t.Fatal(err)
	}
	k1 := s.call(1).Header.Get("Idempotency-Key")
	if !regexp.MustCompile(`^sdk-[0-9a-f-]{36}$`).MatchString(k1) || r.Meta().IdempotencyKey != k1 || r.Meta().Cost != "0.0001" {
		t.Fatalf("key %q meta %+v", k1, r.Meta())
	}
	if c := r.Meta().Concurrency; c == nil || *c != (vber.ConcurrencySlots{Limit: 50, Remaining: 49}) {
		t.Fatalf("X-Concurrency-* %+v", c)
	}
	body := s.json(t, 1)
	if body["temperature"] != 0.2 || body["seed_hint"] != float64(7) || body["model"] != "dev-chat" {
		t.Fatalf("body %v", body)
	}
	_, _ = c.Chat.Completions.New(ctx, vber.ChatCompletionParams{Model: "dev-chat", Messages: msgs}, vber.WithIdempotencyKey("order-42"))
	if s.call(2).Header.Get("Idempotency-Key") != "order-42" {
		t.Fatal("explicit key")
	}
}

func TestRetry503SameKey(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if i == 0 {
			write(w, fixture(t, "error_503"))
			return
		}
		write(w, fixture(t, "chat_completion"))
	})
	c := newClient(t, s, vber.WithMaxRetries(2))
	start := time.Now()
	if _, err := c.Chat.Completions.New(context.Background(), vber.ChatCompletionParams{Model: "m", Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	if s.count() != 2 || time.Since(start) < 900*time.Millisecond {
		t.Fatalf("calls %d after %v", s.count(), time.Since(start))
	}
	if s.call(0).Header.Get("Idempotency-Key") != s.call(1).Header.Get("Idempotency-Key") {
		t.Fatal("retry changed the key")
	}
}

func TestLongRetryAfterIsReturned(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		f := fixture(t, "error_429")
		f.Headers["Retry-After"] = "120"
		write(w, f)
	})
	c := newClient(t, s, vber.WithMaxRetries(2))
	_, err := c.Tasks.New(context.Background(), vber.TaskCreateParams{Model: "m", Input: map[string]any{}})
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrRateLimit) || apiErr.RetryAfter != 120*time.Second || apiErr.Details == nil ||
		apiErr.Details.Limit != 5 || apiErr.Details.Category != "text" || apiErr.Details.Model != nil {
		t.Fatalf("err %#v", err)
	}
	if s.count() != 1 {
		t.Fatalf("calls %d", s.count())
	}
}

func TestConflictRetries(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, fixture(t, "error_409_not_cancellable")) })
	_, err := newClient(t, s, vber.WithMaxRetries(2)).Tasks.Cancel(context.Background(), "task_1")
	if !errors.Is(err, vber.ErrTaskNotCancellable) || !errors.Is(err, vber.ErrConflict) || s.count() != 1 {
		t.Fatalf("task_not_cancellable: err %v calls %d", err, s.count())
	}
	busy := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if i == 0 {
			w.Header().Set("Retry-After", "0")
			writeJSON(w, 409, map[string]any{"error": map[string]any{"type": "conflict_error", "code": "request_in_progress", "message": "m", "request_id": "req_x"}})
			return
		}
		write(w, fixture(t, "task_create"))
	})
	if _, err := newClient(t, busy, vber.WithMaxRetries(2)).Tasks.New(context.Background(), vber.TaskCreateParams{Model: "m"}); err != nil || busy.count() != 2 {
		t.Fatalf("request_in_progress: err %v calls %d", err, busy.count())
	}
	if busy.call(0).Header.Get("Idempotency-Key") != busy.call(1).Header.Get("Idempotency-Key") {
		t.Fatal("retry changed the key")
	}
}

func TestPoolRefusals(t *testing.T) {
	needFixtures(t)
	zero := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		w.Header().Set("Retry-After", "0")
		writeJSON(w, 429, map[string]any{"error": map[string]any{"type": "rate_limit_error", "code": "concurrency_limit_exceeded", "message": "m",
			"request_id": "req_x", "details": map[string]any{"limit": 0, "in_use": 0, "category": "video", "model": "m"}}})
	})
	_, err := newClient(t, zero, vber.WithMaxRetries(2)).Tasks.New(context.Background(), vber.TaskCreateParams{Model: "m"})
	if !errors.Is(err, vber.ErrRateLimit) || zero.count() != 1 {
		t.Fatalf("limit 0 is not retried: err %v calls %d", err, zero.count())
	}
	busy := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if i == 0 {
			f := fixture(t, "error_429")
			f.Headers["Retry-After"] = "0"
			write(w, f)
			return
		}
		write(w, fixture(t, "chat_completion"))
	})
	if _, err := newClient(t, busy, vber.WithMaxRetries(2)).Chat.Completions.New(context.Background(), vber.ChatCompletionParams{Model: "m", Messages: msgs}); err != nil || busy.count() != 2 {
		t.Fatalf("a full pool is retried: err %v calls %d", err, busy.count())
	}
	full := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, fixture(t, "error_429_queue_full")) })
	_, err = newClient(t, full, vber.WithMaxRetries(2)).Tasks.New(context.Background(), vber.TaskCreateParams{Model: "seedance-1-0-pro-fast"})
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrQueueFull) || !errors.Is(err, vber.ErrRateLimit) || apiErr.RetryAfter != 90*time.Second || full.count() != 1 {
		t.Fatalf("queue_full: err %v calls %d", err, full.count())
	}
	d := apiErr.Details
	if d == nil || d.Category != "video" || d.Model == nil || *d.Model != "seedance-1-0-pro-fast" || d.Limit != 2 || d.InUse != 2 || d.Queued != 100 || d.QueueLimit != 100 {
		t.Fatalf("details %+v", d)
	}
}

func TestRetriesExhaustedAnd400NotRetried(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		f := fixture(t, "error_503")
		f.Headers["Retry-After"] = "0"
		write(w, f)
	})
	c := newClient(t, s, vber.WithMaxRetries(2))
	if _, err := c.Account.Get(context.Background()); !errors.Is(err, vber.ErrServiceUnavailable) || !errors.Is(err, vber.ErrServer) {
		t.Fatalf("err %v", err)
	}
	if s.count() != 3 {
		t.Fatalf("calls %d", s.count())
	}
	b := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, fixture(t, "error_400")) })
	_, err := newClient(t, b, vber.WithMaxRetries(2)).Tasks.New(context.Background(), vber.TaskCreateParams{Model: "m"})
	var apiErr *vber.APIError
	if !errors.As(err, &apiErr) || apiErr.Param != "duration" || b.count() != 1 {
		t.Fatalf("err %v calls %d", err, b.count())
	}
}

func TestConnectionErrorsAndTimeouts(t *testing.T) {
	c, _ := vber.NewClient(vber.WithAPIKey("k"), vber.WithBaseURL("http://127.0.0.1:1"), vber.WithMaxRetries(1))
	if _, err := c.Account.Get(context.Background()); !errors.Is(err, vber.ErrConnection) {
		t.Fatalf("err %v", err)
	}
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { time.Sleep(300 * time.Millisecond) })
	c = newClient(t, s, vber.WithTimeout(50*time.Millisecond))
	if _, err := c.Account.Get(context.Background()); !errors.Is(err, vber.ErrTimeout) || !errors.Is(err, vber.ErrConnection) {
		t.Fatalf("err %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Account.Get(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled ctx: %v", err)
	}
}

func TestPathIDs(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, fixture(t, "error_404_task")) })
	c := newClient(t, s)
	if _, err := c.Tasks.Get(context.Background(), "a/b?c"); !errors.Is(err, vber.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := c.Tasks.Get(context.Background(), ""); err == nil {
		t.Fatal("empty id accepted")
	}
}
