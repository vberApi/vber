package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.vber.ai/cli/internal/exitcode"
)

// authorized lists the requests that carried an Authorization header.
func (f *fakeAPI) authorized() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		if a := r.Header.Get("Authorization"); a != "" {
			out = append(out, r.Method+" "+r.Path+" "+a)
		}
	}
	return out
}

func (f *fakeAPI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// loginTo logs the default profile in against api with --base-url (stored in the profile), then
// clears VBER_BASE_URL so the profile's base_url is what commands use.
func loginTo(t *testing.T, h *harness) {
	t.Helper()
	delete(h.env, "VBER_BASE_URL")
	h.stdin = testKey + "\n"
	if r := h.run("auth", "login", "--with-token", "--base-url", h.api.srv.URL); r.code != 0 || strings.Contains(r.stderr, "only sent to") {
		t.Fatalf("login: %d %s", r.code, r.stderr)
	}
	if r := h.run("account"); r.code != 0 {
		t.Fatalf("the key works against its own API: %d %s", r.code, r.stderr)
	}
}

// Regression: the stored key went to whatever API --base-url, VBER_BASE_URL or base_url named
// (a .envrc, a pasted command), because the base URL and the key were resolved independently.
func TestStoredKeyIsNeverSentToAnotherOrigin(t *testing.T) {
	cases := []struct {
		name string
		via  func(h *harness, other string) []string // returns extra args; may change env/config
		want string
	}{
		{"flag", func(_ *harness, other string) []string { return []string{"--base-url", other} }, "(--base-url)"},
		{"env", func(h *harness, other string) []string { h.env["VBER_BASE_URL"] = other; return nil }, "(VBER_BASE_URL)"},
		{"config", func(h *harness, other string) []string {
			if r := h.run("config", "set", "base_url", other); r.code != 0 ||
				!strings.Contains(r.stderr, "will not be sent to "+other) || !strings.Contains(r.stderr, "vber auth login") {
				h.t.Fatalf("config set must warn that the key no longer applies: %d %s", r.code, r.stderr)
			}
			return nil
		}, "log in for this API: vber auth login"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			loginTo(t, h)
			other := newFakeAPI(t)
			extra := c.via(h, other.srv.URL)

			r := h.run(append([]string{"account"}, extra...)...)
			if r.code != exitcode.Usage || !strings.Contains(r.stderr, "was not sent to "+other.srv.URL) ||
				!strings.Contains(r.stderr, h.api.srv.URL) || !strings.Contains(r.stderr, c.want) ||
				!strings.Contains(r.stderr, "VBER_API_KEY") {
				t.Fatalf("must refuse with a usage error: %d %s", r.code, r.stderr)
			}
			if got := other.authorized(); len(got) != 0 || other.count() != 0 {
				t.Fatalf("the stored key reached another origin: %v", got)
			}
			j := h.run(append([]string{"account", "--json"}, extra...)...)
			if j.code != exitcode.Usage || !strings.Contains(j.stderr, `"code":"usage"`) || strings.Contains(j.stderr+r.stderr, testKey) {
				t.Fatalf("json: %d %s", j.code, j.stderr)
			}
			// auth status names the mismatch too rather than checking the key elsewhere.
			if s := h.run(append([]string{"auth", "status"}, extra...)...); s.code != exitcode.Usage {
				t.Fatalf("auth status: %d %s", s.code, s.stderr)
			}
			// Public catalogue calls still work there, without the key.
			if m := h.run(append([]string{"models", "list"}, extra...)...); m.code != 0 {
				t.Fatalf("models list: %d %s", m.code, m.stderr)
			}
			if got := other.authorized(); len(got) != 0 {
				t.Fatalf("an anonymous call carried the stored key: %v", got)
			}
			// An explicit VBER_API_KEY pairs with any base URL.
			h.env["VBER_API_KEY"] = testKey
			if e := h.run(append([]string{"account"}, extra...)...); e.code != 0 || len(other.authorized()) != 1 {
				t.Fatalf("env key: %d %s %v", e.code, e.stderr, other.authorized())
			}
		})
	}
}

// The same origin spelled differently (default port, a path, upper case) is the same API.
func TestStoredKeyMatchesEquivalentBaseURL(t *testing.T) {
	h := newHarness(t)
	loginTo(t, h)
	h.env["VBER_BASE_URL"] = strings.Replace(h.api.srv.URL, "http://", "HTTP://", 1) + "/v1/"
	if r := h.run("account"); r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

// A key stored by an older version (no origin) is bound to the profile's own base_url on first
// read — not to an override in effect at that moment — and the binding is written back.
func TestLegacyStoredKeyBindsToProfileBaseURL(t *testing.T) {
	h := newHarness(t)
	other := newFakeAPI(t)
	writeFile(t, h.cfgDir, "config.json", []byte(`{"profiles":{"default":{"base_url":"`+h.api.srv.URL+`"}}}`))
	cred := writeFile(t, h.cfgDir, "credentials.json", []byte(`{"default":"`+testKey+`"}`))

	h.env["VBER_BASE_URL"] = other.srv.URL
	if r := h.run("account"); r.code != exitcode.Usage || len(other.authorized()) != 0 {
		t.Fatalf("legacy key sent to an override: %d %s %v", r.code, r.stderr, other.authorized())
	}
	b, err := os.ReadFile(cred)
	if err != nil || !strings.Contains(string(b), `"origin": "`+h.api.srv.URL+`"`) {
		t.Fatalf("binding not written back: %v %s", err, b)
	}
	delete(h.env, "VBER_BASE_URL")
	if r := h.run("account"); r.code != 0 {
		t.Fatalf("legacy key against its own API: %d %s", r.code, r.stderr)
	}
}

// Regression: profiles ticked a key that the profile's base_url never gets.
func TestProfilesShowAKeyOfAnotherAPI(t *testing.T) {
	h := newHarness(t)
	writeFile(t, h.cfgDir, "config.json", []byte(`{"profiles":{"default":{"base_url":"https://api.vber.ai"}}}`))
	writeFile(t, h.cfgDir, "credentials.json", []byte(`{"default":{"key":"`+testKey+`","origin":"https://other.example"}}`))
	if r := h.run("config", "profiles"); r.code != 0 || !strings.Contains(r.stdout, "for https://other.example") || strings.Contains(r.stdout, "✓") {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	if r := h.run("config", "profiles", "--json"); !strings.Contains(r.stdout, `"key_for": "https://other.example"`) {
		t.Fatal(r.stdout)
	}
}

// Logging in through VBER_BASE_URL binds the key to that API and says the profile points
// elsewhere; --base-url stores the URL in the profile, so no note is needed.
func TestLoginBindsToTheAPIItChecked(t *testing.T) {
	h := newHarness(t) // VBER_BASE_URL = the fake API; the profile has no base_url
	h.stdin = testKey + "\n"
	r := h.run("auth", "login", "--with-token")
	if r.code != 0 || !strings.Contains(r.stderr, "only sent to "+h.api.srv.URL) {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	b, err := os.ReadFile(filepath.Join(h.cfgDir, "credentials.json"))
	if err != nil || !strings.Contains(string(b), `"origin": "`+h.api.srv.URL+`"`) {
		t.Fatalf("%v %s", err, b)
	}
	delete(h.env, "VBER_BASE_URL") // the default API: not the one the key was checked against
	if a := h.run("account"); a.code != exitcode.Usage || !strings.Contains(a.stderr, "log in for this API") {
		t.Fatalf("%d %s", a.code, a.stderr)
	}
	h2 := newHarness(t)
	loginTo(t, h2)
	if r := h2.run("auth", "status"); r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}
