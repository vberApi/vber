package vber

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// The host named in a transfer error is the same in every SDK: the lowercased host name, plus
// :port only when the port is not the scheme's default.
func TestShownHost(t *testing.T) {
	for in, want := range map[string]string{
		"HTTPS://CDN.Example:443/x":        "cdn.example",
		"https://cdn.example/x":            "cdn.example",
		"https://cdn.example:8443/x":       "cdn.example:8443",
		"http://CDN.example:80/x":          "cdn.example",
		"http://cdn.example:443/x":         "cdn.example:443",
		"https://cdn.example:80/x":         "cdn.example:80",
		"http://localhost:59100/x":         "localhost:59100",
		"http://127.0.0.1:8080/x?sig=abc":  "127.0.0.1:8080",
		"https://[2001:DB8::1]:443/x":      "[2001:db8::1]",
		"http://[2001:db8::1]:8080/x":      "[2001:db8::1]:8080",
		"https://user:pw@Storage.Test/x/y": "storage.test",
	} {
		if got := shownHost(mustURL(t, in)); got != want {
			t.Errorf("shownHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsAPIHostComparesOrigins(t *testing.T) {
	c := &Client{cfg: config{baseURL: "https://api.vber.ai"}}
	for in, want := range map[string]bool{
		"https://api.vber.ai/v1/files/f/content":     true,
		"https://API.VBER.AI:443/v1/files/f/content": true,
		"HTTPS://api.vber.ai/x":                      true,
		"http://api.vber.ai/x":                       false,
		"https://api.vber.ai:8443/x":                 false,
		"https://cdn.vber.ai/x":                      false,
	} {
		if got := c.isAPIHost(mustURL(t, in)); got != want {
			t.Errorf("isAPIHost(%q) = %v, want %v", in, got, want)
		}
	}
	local := &Client{cfg: config{baseURL: "http://localhost:80"}}
	if !local.isAPIHost(mustURL(t, "http://LOCALHOST/x")) || local.isAPIHost(mustURL(t, "http://localhost:7080/x")) {
		t.Error("explicit default port in the base URL")
	}
}

// A RoundTripper that answers without setting Response.Request.
type bareTransport struct{ status int }

func (b bareTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: b.status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("<Error><BucketName>b</BucketName></Error>"))}, nil
}

func TestTransferErrorWithoutResponseRequest(t *testing.T) {
	c, err := NewClient(WithBaseURL("https://api.vber.ai"), WithAPIKey("sk-vb-x"), WithMaxRetries(0),
		WithHTTPClient(&http.Client{Transport: bareTransport{status: 403}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		_, _, _, _, err := c.do(context.Background(), call{method: method, path: "https://CDN.Example:443/out.mp4?sig=abc", external: true, raw: []byte("x")}, nil)
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != 403 {
			t.Fatalf("%s: %v", method, err)
		}
		want := "could not download the file: HTTP 403 from cdn.example"
		if method == http.MethodPut {
			want = "could not upload the file: HTTP 403 to cdn.example"
		}
		if apiErr.Message != want || len(apiErr.Body) != 0 {
			t.Fatalf("%s: message %q", method, apiErr.Message)
		}
	}
}

// Result downloads follow at most five redirects and never from https to http, like every SDK.
func TestDownloadRedirectPolicy(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hop" {
			n, _ := strconv.Atoi(r.URL.Query().Get("n"))
			if n > 0 {
				http.Redirect(w, r, fmt.Sprintf("/hop?n=%d&sig=secret", n-1), http.StatusFound)
				return
			}
		}
		_, _ = io.WriteString(w, "file")
	}))
	defer plain.Close()
	var tlsHits int
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tlsHits++
		http.Redirect(w, r, plain.URL+"/out.mp4?sig=secret", http.StatusFound)
	}))
	defer tls.Close()

	c, err := NewClient(WithBaseURL("https://api.vber.ai"), WithAPIKey("sk-vb-x"), WithMaxRetries(2), WithHTTPClient(tls.Client()))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	b, err := c.download(ctx, plain.URL+"/hop?n=5", nil)
	if err != nil {
		t.Fatalf("five redirects: %v", err)
	}
	got, _ := b.Bytes()
	if string(got) != "file" {
		t.Fatalf("body %q", got)
	}

	_, err = c.download(ctx, plain.URL+"/hop?n=6", nil)
	if err == nil || !strings.Contains(err.Error(), "too many redirects downloading the file from 127.0.0.1:") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("six redirects: %v", err)
	}

	_, err = c.download(ctx, tls.URL+"/out.mp4", nil)
	var re *redirectError
	if !errors.As(err, &re) || !strings.Contains(err.Error(), "refusing a redirect from https to http downloading the file from 127.0.0.1:") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("https to http: %v", err)
	}
	if tlsHits != 1 {
		t.Fatalf("a refused redirect is not retried: %d requests", tlsHits)
	}
}
