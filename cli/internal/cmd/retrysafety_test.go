package cmd

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/exitcode"
)

// A rerun of a command that names a local file must send the same request body, so that the same
// --idempotency-key replays the first result instead of failing idempotency_key_reused.
func TestRerunWithLocalFileReusesTheUpload(t *testing.T) {
	h := newHarness(t).loggedIn()
	p := writeFile(t, t.TempDir(), "photo.png", []byte("\x89PNG-rerun"))
	args := []string{"run", "upscale", "img-up", "--image-url", p, "--scale", "2", "--no-wait", "--idempotency-key", "k-rerun"}
	first := h.run(args...)
	if first.code != 0 {
		t.Fatalf("%d %s", first.code, first.stderr)
	}
	body1 := string(h.api.last("POST", "/v1/tasks").Body)
	second := h.run(args...)
	if second.code != 0 {
		t.Fatalf("%d %s", second.code, second.stderr)
	}
	if n := h.api.countOf("POST", "/v1/files"); n != 1 {
		t.Fatalf("the rerun uploaded again (%d uploads)", n)
	}
	last := h.api.last("POST", "/v1/tasks")
	if string(last.Body) != body1 || last.Header.Get("Idempotency-Key") != "k-rerun" {
		t.Fatalf("the rerun changed the request:\n%s\n%s", body1, last.Body)
	}
	if !strings.Contains(second.stderr, "Using photo.png") || !strings.Contains(second.stderr, "file_1") {
		t.Fatalf("the reuse is shown: %s", second.stderr)
	}

	// quote then run: one upload.
	if q := h.run("quote", "img-up", "--input", `{"image_url":"`+p+`","scale":3}`); q.code != 0 {
		t.Fatalf("%d %s", q.code, q.stderr)
	}
	if n := h.api.countOf("POST", "/v1/files"); n != 1 {
		t.Fatalf("quote uploaded again (%d uploads)", n)
	}

	// The cache is owner-only and names neither the file, its path nor the key.
	cache := filepath.Join(h.cfgDir, uploadCacheFile)
	st, err := os.Stat(cache)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("cache mode %v", st.Mode().Perm())
	}
	raw, _ := os.ReadFile(cache)
	for _, leak := range []string{"photo", p, testKey, "sk-vb-"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("the cache holds %q: %s", leak, raw)
		}
	}
}

func TestChangedOrGoneFileIsUploadedAgain(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	p := writeFile(t, dir, "photo.png", []byte("\x89PNG-one"))
	run := func() result {
		r := h.run("run", "upscale", "img-up", "--image-url", p, "--no-wait")
		if r.code != 0 {
			t.Fatalf("%d %s", r.code, r.stderr)
		}
		return r
	}
	run()
	// Other bytes under the same name are another file.
	writeFile(t, dir, "photo.png", []byte("\x89PNG-two"))
	run()
	if n := h.api.countOf("POST", "/v1/files"); n != 2 {
		t.Fatalf("changed bytes are uploaded (%d uploads)", n)
	}
	// A file the API no longer has (expired, deleted) is uploaded again and the cache follows.
	h.api.mu.Lock()
	h.api.goneFiles["file_2"] = true
	h.api.mu.Unlock()
	run()
	run()
	if n := h.api.countOf("POST", "/v1/files"); n != 3 {
		t.Fatalf("a gone file is uploaded once more (%d uploads)", n)
	}
	var body map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/tasks").Body, &body)
	if body["input"].(map[string]any)["image_url"] != "https://api.test/v1/files/file_3" {
		t.Fatalf("input %v", body["input"])
	}
	// The same API and key share the cache however the base URL is spelled.
	h.env["VBER_BASE_URL"] = h.api.srv.URL + "/v1/"
	run()
	if n := h.api.countOf("POST", "/v1/files"); n != 3 {
		t.Fatalf("the same API and key share the cache (%d uploads)", n)
	}
}

func TestUploadCacheIsScopedToTheKey(t *testing.T) {
	scope := func(base, key string) string {
		c, err := api.New(api.Options{BaseURL: base, APIKey: key})
		if err != nil {
			t.Fatal(err)
		}
		return c.Scope()
	}
	a, b := scope("https://api.example", testKey), scope("https://api.example", testKey+"x")
	if a == b || a == scope("https://other.example", testKey) || a != scope("https://API.example:443/v1", testKey) {
		t.Fatal("the scope is the API origin and the key")
	}
	lf := &api.LocalFile{Size: 4, SHA256: "ab", ContentType: "image/png"}
	if uploadCacheKey(a, lf) == uploadCacheKey(b, lf) || strings.Contains(a, testKey) {
		t.Fatal("two keys share a cache entry")
	}
}

// eofAPI reads each request in full, records its Idempotency-Key and closes the connection
// without answering: the request was delivered, the answer lost.
func eofAPI(t *testing.T) (string, func() []string) {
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
			if req, err := http.ReadRequest(bufio.NewReader(conn)); err == nil {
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

func TestLostAnswerNamesTheIdempotencyKey(t *testing.T) {
	h := newHarness(t).loggedIn()
	base, keys := eofAPI(t)
	h.env["VBER_BASE_URL"] = base

	j := h.run("run", "chat", "talk-1", "hello", "--no-stream", "--json")
	if j.code != exitcode.Network {
		t.Fatalf("exit %d: %s", j.code, j.stderr)
	}
	sent := keys()
	if len(sent) == 0 {
		t.Fatal("the request was not delivered")
	}
	v := mustJSON(t, j.stderr)["error"].(map[string]any)
	if v["idempotency_key"] != sent[0] || v["code"] != "network" {
		t.Fatalf("json error %v (sent under %q)", v, sent[0])
	}
	if strings.Contains(v["message"].(string), "could not reach") {
		t.Fatalf("a delivered request is not 'could not reach': %v", v["message"])
	}

	r := h.run("run", "chat", "talk-1", "hello", "--no-stream", "--idempotency-key", "k-lost")
	if r.code != exitcode.Network {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	for _, want := range []string{"closed without a complete answer", "The request may have reached the API.",
		"rerun the same command with --idempotency-key k-lost to get its result without paying twice"} {
		if !strings.Contains(r.stderr, want) {
			t.Fatalf("missing %q in\n%s", want, r.stderr)
		}
	}
	if strings.Contains(r.stderr, "Could not reach") {
		t.Fatalf("a delivered request is not 'could not reach':\n%s", r.stderr)
	}
}

func TestUnreachableAPIOffersNoReplay(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.env["VBER_BASE_URL"] = "http://127.0.0.1:1"
	r := h.run("run", "chat", "talk-1", "hello", "--no-stream", "--idempotency-key", "k-none")
	if r.code != exitcode.Network || !strings.Contains(r.stderr, "Could not reach") || strings.Contains(r.stderr, "may have reached") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	j := h.run("run", "chat", "talk-1", "hello", "--no-stream", "--idempotency-key", "k-none", "--json")
	if v := mustJSON(t, j.stderr)["error"].(map[string]any); v["idempotency_key"] != "k-none" {
		t.Fatalf("json error %v", v)
	}
}

func TestBrokenStreamNamesTheIdempotencyKey(t *testing.T) {
	h := newHarness(t).loggedIn()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hel\"}}]}\n\n")
		w.(http.Flusher).Flush()
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	t.Cleanup(srv.Close)
	h.env["VBER_BASE_URL"] = srv.URL
	r := h.run("run", "chat", "talk-1", "hello", "--idempotency-key", "k-stream")
	if r.code != exitcode.Network {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	if !strings.Contains(r.stderr, "--idempotency-key k-stream") || !strings.Contains(r.stderr, "may have reached the API") {
		t.Fatalf("hint:\n%s", r.stderr)
	}
}

// Regression (devx r4): a stream that fails after delivering output is charged for that output, and
// its Idempotency-Key then replays the same 502 generation_failed with X-Cost for 24 hours, so a
// rerun under that key never runs again. The CLI dropped the cost of both and said nothing of it.
func TestChargedStreamFailureReportsTheCharge(t *testing.T) {
	h := newHarness(t).loggedIn()
	charged := map[string]bool{} // keys whose stream failed after delivering output
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		key := r.Header.Get("Idempotency-Key")
		switch {
		case charged[key]: // the replay of the charged failure: nothing runs
			w.Header().Set("X-Cost", "0.0001")
			apiErr(w, 502, "api_error", "generation_failed", "The generation failed.")
		case key == "k-free": // a failure before any output: nothing charged, no X-Cost
			apiErr(w, 502, "api_error", "generation_failed", "The generation failed.")
		case strings.Contains(string(raw), `"stream":true`):
			charged[key] = true
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("X-Request-Id", "req_stream00000000000000000001")
			w.WriteHeader(200)
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hel\"}}]}\n\n"+
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1,\"total_tokens\":4,\"cost\":\"0.0001\"}}\n\n"+
				"data: {\"error\":{\"type\":\"api_error\",\"code\":\"generation_failed\",\"message\":\"The generation failed.\",\"request_id\":\"req_stream00000000000000000001\"}}\n\n"+
				"data: [DONE]\n\n")
		default:
			t.Errorf("unexpected request %s %s", key, raw)
		}
	}))
	t.Cleanup(srv.Close)
	h.env["VBER_BASE_URL"] = srv.URL

	r := h.run("run", "chat", "talk-1", "hello", "--idempotency-key", "k-charged")
	if r.code != exitcode.Server || !strings.Contains(r.stdout, "Hel") {
		t.Fatalf("exit %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.stderr)
	}
	for _, want := range []string{"generation_failed", "charged $0.0001", "new --idempotency-key"} {
		if !strings.Contains(r.stderr, want) {
			t.Fatalf("want %q in\n%s", want, r.stderr)
		}
	}
	// The documented rerun: the same key returns the same failure with its cost (never a run).
	j := h.run("run", "chat", "talk-1", "hello", "--idempotency-key", "k-charged", "--json")
	e := mustJSON(t, j.stderr)["error"].(map[string]any)
	if j.code != exitcode.Server || e["code"] != "generation_failed" || e["cost"] != "0.0001" {
		t.Fatalf("exit %d, error %v", j.code, e)
	}
	// Uncharged: no cost and no "new key" advice (a retry under the key runs again).
	f := h.run("run", "chat", "talk-1", "hello", "--no-stream", "--idempotency-key", "k-free")
	if f.code != exitcode.Server || strings.Contains(f.stderr, "charged") || strings.Contains(f.stderr, "new --idempotency-key") {
		t.Fatalf("exit %d: %s", f.code, f.stderr)
	}
	fj := h.run("run", "chat", "talk-1", "hello", "--no-stream", "--idempotency-key", "k-free", "--json")
	if _, ok := mustJSON(t, fj.stderr)["error"].(map[string]any)["cost"]; ok {
		t.Fatalf("an uncharged failure has no cost: %s", fj.stderr)
	}
}
