package config

import (
	"os"
	"path/filepath"
	"runtime"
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
