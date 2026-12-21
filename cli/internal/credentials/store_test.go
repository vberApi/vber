package credentials

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.vber.ai/cli/internal/brand"
)

type memRing struct {
	m    map[string]string
	fail bool
}

func (r *memRing) Get(s, u string) (string, error) {
	if r.fail {
		return "", errors.New("no keychain")
	}
	v, ok := r.m[s+"/"+u]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}

func (r *memRing) Set(s, u, v string) error {
	if r.fail {
		return errors.New("no keychain")
	}
	r.m[s+"/"+u] = v
	return nil
}

func (r *memRing) Delete(s, u string) error {
	if r.fail {
		return errors.New("no keychain")
	}
	if _, ok := r.m[s+"/"+u]; !ok {
		return errors.New("not found")
	}
	delete(r.m, s+"/"+u)
	return nil
}

const key = "sk-vb-unit-test-key-0000000000000000000000000"

const origin = "https://api.example.test"

var entry = Entry{Key: key, Origin: origin}

func TestKeychainFirst(t *testing.T) {
	dir := t.TempDir()
	ring := &memRing{m: map[string]string{}}
	s := New(dir, ring)
	res, err := s.Set("default", entry)
	if err != nil || res.Source != SourceKeychain {
		t.Fatalf("set: %+v %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "credentials.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("no file may be written when the keychain works")
	}
	v, src, err := s.Get("default")
	if err != nil || v != entry || src != SourceKeychain {
		t.Fatalf("get: %q %s %v", v, src, err)
	}
	if removed, err := s.Delete("default"); err != nil || !removed {
		t.Fatalf("delete: %v %v", removed, err)
	}
	if _, _, err := s.Get("default"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestFileFallback(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cfg")
	s := New(dir, &memRing{m: map[string]string{}, fail: true})
	res, err := s.Set("staging", entry)
	if err != nil || res.Source != SourceFile || res.FallbackReason == nil {
		t.Fatalf("set: %+v %v", res, err)
	}
	file := filepath.Join(dir, "credentials.json")
	if runtime.GOOS != "windows" {
		st, err := os.Stat(file)
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("file mode %v %v", st.Mode().Perm(), err)
		}
		dst, _ := os.Stat(dir)
		if dst.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode %v", dst.Mode().Perm())
		}
	}
	v, src, err := s.Get("staging")
	if err != nil || v != entry || src != SourceFile {
		t.Fatalf("get: %q %s %v", v, src, err)
	}
	if _, _, err := s.Get("default"); !errors.Is(err, ErrNotFound) {
		t.Fatal("other profiles are separate")
	}
	if removed, err := s.Delete("staging"); err != nil || !removed {
		t.Fatalf("delete: %v %v", removed, err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the empty credentials file is removed")
	}
}

func TestDisabledKeychainAndInsecureFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	dir := t.TempDir()
	s := New(dir, nil)
	res, err := s.Set("default", entry)
	if err != nil || !errors.Is(res.FallbackReason, ErrKeychainDisabled) {
		t.Fatalf("%+v %v", res, err)
	}
	file := filepath.Join(dir, "credentials.json")
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err = s.Get("default")
	if !errors.Is(err, ErrInsecurePermissions) || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("a world-readable credentials file must be refused: %v", err)
	}
}

func TestKeychainWriteRemovesStaleFileCopy(t *testing.T) {
	dir := t.TempDir()
	ring := &memRing{m: map[string]string{}, fail: true}
	s := New(dir, ring)
	if _, err := s.Set("default", entry); err != nil {
		t.Fatal(err)
	}
	ring.fail = false
	if res, err := s.Set("default", Entry{Key: key + "2", Origin: origin}); err != nil || res.Source != SourceKeychain {
		t.Fatal(res, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "credentials.json")); err == nil && strings.Contains(string(b), key) {
		t.Fatal("the old file copy must be removed")
	}
}

// Entries written before keys were bound to an origin (a bare key in the keychain, a string per
// profile in the file) still read, with no origin, and Rewrite binds them where they are.
func TestLegacyEntriesReadUnboundAndRewriteInPlace(t *testing.T) {
	dir := t.TempDir()
	ring := &memRing{m: map[string]string{brand.KeyringService + "/kc": key}}
	file := filepath.Join(dir, "credentials.json")
	if err := os.WriteFile(file, []byte(`{"f": "`+key+`", "bound": {"key": "`+key+`", "origin": "`+origin+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(dir, ring)
	for profile, want := range map[string]Source{"kc": SourceKeychain, "f": SourceFile} {
		e, src, err := s.Get(profile)
		if err != nil || e != (Entry{Key: key}) || src != want {
			t.Fatalf("%s: %+v %s %v", profile, e, src, err)
		}
		if err := s.Rewrite(profile, src, entry); err != nil {
			t.Fatal(err)
		}
		e, src, err = s.Get(profile)
		if err != nil || e != entry || src != want {
			t.Fatalf("%s after rewrite: %+v %s %v (must stay where it was)", profile, e, src, err)
		}
	}
	if !strings.HasPrefix(ring.m[brand.KeyringService+"/kc"], "{") || len(ring.m) != 1 {
		t.Fatalf("keychain: %v", ring.m)
	}
	if e, _, err := s.Get("bound"); err != nil || e != entry {
		t.Fatalf("bound file entry: %+v %v", e, err)
	}
	if err := os.WriteFile(file, []byte(`{"x": 42}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("x"); err == nil || !strings.Contains(err.Error(), "not valid") {
		t.Fatalf("a malformed entry must be refused: %v", err)
	}
	ring.m[brand.KeyringService+"/bad"] = "{not json"
	if _, _, err := s.Get("bad"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("a malformed keychain entry must be an error: %v", err)
	}
}
