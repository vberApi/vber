package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "vber")
	f, err := Load(dir)
	if err != nil || f.Current() != DefaultProfile {
		t.Fatal(err, f.Current())
	}
	if err := f.Ensure("local").Set("base_url", "http://localhost:7080/"); err != nil {
		t.Fatal(err)
	}
	if err := f.Ensure("local").Set("output", "json"); err != nil {
		t.Fatal(err)
	}
	f.CurrentProfile = "local"
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(f.Path())
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode().Perm())
		}
	}
	g, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if g.Current() != "local" || g.Profile("local").BaseURL != "http://localhost:7080" || g.Profile("local").Output != "json" {
		t.Fatalf("%+v", g.Profile("local"))
	}
	if names := g.Names(); len(names) != 2 || names[0] != DefaultProfile {
		t.Fatal(names)
	}
}

func TestValidation(t *testing.T) {
	p := &Profile{}
	if p.Set("output", "yaml") == nil || p.Set("locale", "fr") == nil || p.Set("nope", "x") == nil {
		t.Fatal("invalid settings must be refused")
	}
	if _, err := p.Get("nope"); err == nil {
		t.Fatal("unknown key")
	}
	if err := p.Set("max_"+"cost", "1"); err == nil || !strings.Contains(err.Error(), "renamed max_cost_estimate") {
		t.Fatalf("the former key must name its rename: %v", err)
	}
	for _, bad := range []string{"", "a/b", "../x", "with space", string(make([]byte, 65))} {
		if ValidateProfileName(bad) == nil {
			t.Errorf("profile %q accepted", bad)
		}
	}
	if ValidateProfileName("prod-eu.1_a") != nil {
		t.Error("valid name refused")
	}
}

func TestDir(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if d, _ := Dir(env(map[string]string{"VBER_CONFIG_DIR": "/x"})); d != "/x" {
		t.Fatal(d)
	}
	if runtime.GOOS != "windows" {
		if d, _ := Dir(env(map[string]string{"XDG_CONFIG_HOME": "/xdg"})); d != filepath.Join("/xdg", "vber") {
			t.Fatal(d)
		}
	}
}

// A limit set with a release before 0.4.0 was stored as max_cost. It is carried over on load, so it
// keeps refusing dearer requests, and written back under the new name only.
func TestLoadCarriesTheFormerMaxCostOver(t *testing.T) {
	dir := t.TempDir()
	old := `{"current_profile":"default","profiles":{"default":{"max_cost":"1.5000"},"both":{"max_cost":"9.0000","max_cost_estimate":"2.0000"}}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["default"].MaxCostEstimate; got != "1.5000" {
		t.Fatalf("carried limit %q, want 1.5000", got)
	}
	if got := f.Profiles["both"].MaxCostEstimate; got != "2.0000" {
		t.Fatalf("the new name wins: %q", got)
	}
	if err := f.Save(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); strings.Contains(s, `"max_cost"`) || !strings.Contains(s, `"max_cost_estimate": "1.5000"`) && !strings.Contains(s, `"max_cost_estimate":"1.5000"`) {
		t.Fatalf("saved file: %s", s)
	}
}
