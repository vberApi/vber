package vber_test

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	vber "go.vber.ai/sdk"
)

const testKey = "sk-vb-UnitTestKey000000000000000000000000000000"

type fixtureResponse struct {
	Status     int               `json:"status"`
	Headers    map[string]string `json:"headers"`
	Body       json.RawMessage   `json:"body"`
	BodyText   *string           `json:"body_text"`
	BodyBase64 *string           `json:"body_base64"`
}

type fixtureFile struct {
	Response fixtureResponse `json:"response"`
}

func fixture(t *testing.T, name string) fixtureResponse {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "fixtures", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var f fixtureFile
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	return f.Response
}

func fixtureBody(t *testing.T, name string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(fixture(t, name).Body, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func write(w http.ResponseWriter, r fixtureResponse) {
	for k, v := range r.Headers {
		w.Header().Set(k, v)
	}
	w.WriteHeader(r.Status)
	switch {
	case r.BodyText != nil:
		_, _ = io.WriteString(w, *r.BodyText)
	case r.BodyBase64 != nil:
		b, _ := base64.StdEncoding.DecodeString(*r.BodyBase64)
		_, _ = w.Write(b)
	case len(r.Body) > 0:
		_, _ = w.Write(r.Body)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type recorded struct {
	Method string
	Path   string
	Query  map[string][]string
	Header http.Header
	Body   []byte
}

type server struct {
	*httptest.Server
	mu    sync.Mutex
	calls []recorded
}

func (s *server) call(i int) recorded {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[i]
}

func (s *server) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *server) json(t *testing.T, i int) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(s.call(i).Body, &m); err != nil {
		t.Fatalf("body %d: %v", i, err)
	}
	return m
}

// newServer records every request and answers with handler(w, r, index).
func newServer(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, i int)) *server {
	t.Helper()
	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		i := len(s.calls)
		s.calls = append(s.calls, recorded{r.Method, r.URL.Path, r.URL.Query(), r.Header.Clone(), body})
		s.mu.Unlock()
		handler(w, r, i)
	}))
	t.Cleanup(s.Close)
	return s
}

func newClient(t *testing.T, s *server, opts ...vber.Option) *vber.Client {
	t.Helper()
	base := []vber.Option{vber.WithAPIKey(testKey), vber.WithBaseURL(s.URL), vber.WithMaxRetries(0)}
	c, err := vber.NewClient(append(base, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
