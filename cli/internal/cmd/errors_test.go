package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.vber.ai/cli/internal/exitcode"
)

// scopeAPI answers like the gateway for one kind of key: an agent key is refused on every /v1 call
// (with or without the message naming the MCP endpoint), a read-only key and a key of another
// scope read the account but are refused on writes.
func scopeAPI(t *testing.T, kind string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refuse := func(msg string) { apiErr(w, 403, "permission_error", "scope_not_allowed", msg) }
		switch {
		case kind == "agent":
			refuse("Agent keys can only be used with the MCP endpoint (/mcp).")
		case kind == "agent-unworded":
			refuse("The API key does not have permission for this operation.")
		case r.Method == http.MethodGet && r.URL.Path == "/v1/account":
			scopes := []string{"all"}
			if kind == "read_only" {
				scopes = []string{"read_only"}
			}
			writeJSON(w, 200, map[string]any{"object": "account", "id": "acct_1", "status": "active",
				"key": map[string]any{"id": "key_1", "name": "CI", "kind": "regular", "scopes": scopes}})
		default:
			refuse("The API key does not have permission for this operation.")
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestScopeNotAllowedHintNamesTheKind(t *testing.T) {
	cases := []struct {
		kind, want, notWant string
		login               bool
	}{
		// The reported case: an agent key given to the CLI is not read-only.
		{kind: "agent", login: true, want: "agent keys work only with the MCP server (", notWant: "read-only"},
		{kind: "agent", want: "/mcp); use a regular or sandbox key for vber", notWant: "read-only"},
		// Without the wording, the account lookup (refused only to agent keys) still tells.
		{kind: "agent-unworded", want: "agent keys work only with the MCP server", notWant: "read-only"},
		{kind: "read_only", want: "this key is read-only; use a key with full access"},
		{kind: "other", want: "this key's scope does not allow this command; see the key with: vber auth status", notWant: "read-only"},
	}
	for _, c := range cases {
		name := c.kind
		if c.login {
			name += "/login"
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			base := scopeAPI(t, c.kind)
			h.env["VBER_BASE_URL"] = base
			var r result
			if c.login {
				h.stdin = testKey + "\n"
				r = h.run("auth", "login", "--with-token")
			} else {
				h.loggedIn()
				r = h.run("tasks", "cancel", "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA")
			}
			if r.code != exitcode.Permission {
				t.Fatalf("exit %d, want %d: %s", r.code, exitcode.Permission, r.stderr)
			}
			if !strings.Contains(r.stderr, "scope_not_allowed") || !strings.Contains(r.stderr, c.want) {
				t.Fatalf("hint: want %q in\n%s", c.want, r.stderr)
			}
			if c.notWant != "" && strings.Contains(r.stderr, c.notWant) {
				t.Fatalf("hint must not say %q:\n%s", c.notWant, r.stderr)
			}
			if strings.HasPrefix(c.kind, "agent") && !strings.Contains(r.stderr, base+"/mcp") {
				t.Fatalf("the hint names this API's MCP endpoint (%s/mcp):\n%s", base, r.stderr)
			}
			if strings.Contains(r.stderr, testKey) {
				t.Fatal("the key was printed")
			}
		})
	}
}
