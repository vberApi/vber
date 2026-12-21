// Package credentials keeps API keys in the OS keychain (macOS Keychain, Windows Credential
// Manager, the Secret Service on Linux), one entry per profile. When no keychain is available —
// a headless server, a container, VBER_NO_KEYRING=1 — keys go to a credentials file readable by
// the owner only (0600 in a 0700 directory), and a group/world-readable file is refused.
//
// Each key is stored with the API origin it was checked against (Entry.Origin), so the CLI never
// sends it to another API that a flag, an environment variable or an edited setting names.
package credentials

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/zalando/go-keyring"

	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/config"
)

// Source says where a key came from.
type Source string

// Sources.
const (
	SourceKeychain Source = "keychain"
	SourceFile     Source = "file"
	SourceEnv      Source = "env"
)

// ErrNotFound means no key is stored for the profile.
var ErrNotFound = errors.New("no API key stored")

// ErrKeychainDisabled is the fallback reason when the keychain was switched off on purpose.
var ErrKeychainDisabled = errors.New("the keychain is disabled")

// Entry is a stored key and the origin (scheme://host[:port]) of the API it was checked against.
// An entry written before origins were recorded has an empty Origin; the caller binds it once.
type Entry struct {
	Key    string `json:"key"`
	Origin string `json:"origin,omitempty"`
}

// encodeSecret is the keychain secret of an entry: JSON when bound, the bare key otherwise.
func encodeSecret(e Entry) (string, error) {
	if e.Origin == "" {
		return e.Key, nil
	}
	b, err := json.Marshal(e)
	return string(b), err
}

// decodeSecret reads a keychain secret: a JSON entry, or a bare key stored by an older version.
func decodeSecret(v string) (Entry, error) {
	if !strings.HasPrefix(v, "{") {
		return Entry{Key: v}, nil
	}
	var e Entry
	if err := json.Unmarshal([]byte(v), &e); err != nil || e.Key == "" {
		return Entry{}, errors.New("the keychain entry is not a valid credential; run: " + brand.Binary + " auth login")
	}
	return e, nil
}

// Keyring is the subset of go-keyring the store uses (replaceable in tests).
type Keyring interface {
	Get(service, user string) (string, error)
	Set(service, user, secret string) error
	Delete(service, user string) error
}

type osKeyring struct{}

func (osKeyring) Get(s, u string) (string, error) { return keyring.Get(s, u) }
func (osKeyring) Set(s, u, v string) error        { return keyring.Set(s, u, v) }
func (osKeyring) Delete(s, u string) error        { return keyring.Delete(s, u) }

// OSKeyring returns the platform keychain.
func OSKeyring() Keyring { return osKeyring{} }

// Store reads and writes keys.
type Store struct {
	ring    Keyring // nil disables the keychain
	file    string
	timeout time.Duration
}

// New returns a store whose fallback file lives in the configuration directory. A nil ring uses
// the file only.
func New(configDir string, ring Keyring) *Store {
	return &Store{ring: ring, file: filepath.Join(configDir, "credentials.json"), timeout: 5 * time.Second}
}

// FilePath is the fallback file location.
func (s *Store) FilePath() string { return s.file }

// Get returns the entry of a profile and where it was found.
func (s *Store) Get(profile string) (Entry, Source, error) {
	if s.ring != nil {
		v, err := s.withTimeout(func() (string, error) { return s.ring.Get(brand.KeyringService, profile) })
		if err == nil && v != "" {
			e, err := decodeSecret(v)
			return e, SourceKeychain, err
		}
	}
	keys, err := s.readFile()
	if err != nil {
		return Entry{}, "", err
	}
	if e := keys[profile]; e.Key != "" {
		return e, SourceFile, nil
	}
	return Entry{}, "", ErrNotFound
}

// SetResult says where a key went and, for a fallback, why the keychain was not used.
type SetResult struct {
	Source         Source
	FallbackReason error
}

// Set stores the entry: in the keychain when possible, else in the file.
func (s *Store) Set(profile string, e Entry) (SetResult, error) {
	secret, err := encodeSecret(e)
	if err != nil {
		return SetResult{}, err
	}
	var ringErr error
	if s.ring != nil {
		_, ringErr = s.withTimeout(func() (string, error) { return "", s.ring.Set(brand.KeyringService, profile, secret) })
		if ringErr == nil {
			// A stale copy in the file must not outlive the keychain entry.
			_ = s.deleteFromFile(profile)
			return SetResult{Source: SourceKeychain}, nil
		}
	} else {
		ringErr = ErrKeychainDisabled
	}
	keys, err := s.readFile()
	if err != nil {
		return SetResult{FallbackReason: ringErr}, err
	}
	keys[profile] = e
	if err := s.writeFile(keys); err != nil {
		return SetResult{FallbackReason: ringErr}, err
	}
	return SetResult{Source: SourceFile, FallbackReason: ringErr}, nil
}

// Rewrite replaces the entry of a profile where Get found it (src), without moving it between the
// keychain and the file: binding an older entry to its origin must not relocate the key.
func (s *Store) Rewrite(profile string, src Source, e Entry) error {
	switch src {
	case SourceKeychain:
		if s.ring == nil {
			return ErrKeychainDisabled
		}
		secret, err := encodeSecret(e)
		if err != nil {
			return err
		}
		_, err = s.withTimeout(func() (string, error) { return "", s.ring.Set(brand.KeyringService, profile, secret) })
		return err
	case SourceFile:
		keys, err := s.readFile()
		if err != nil {
			return err
		}
		keys[profile] = e
		return s.writeFile(keys)
	}
	return fmt.Errorf("cannot rewrite a %s credential", src)
}

// Delete removes the key of a profile everywhere. It reports whether anything was removed.
func (s *Store) Delete(profile string) (bool, error) {
	removed := false
	if s.ring != nil {
		_, err := s.withTimeout(func() (string, error) { return "", s.ring.Delete(brand.KeyringService, profile) })
		if err == nil {
			removed = true
		}
	}
	keys, err := s.readFile()
	if err != nil {
		return removed, err
	}
	if _, ok := keys[profile]; ok {
		removed = true
		if err := s.deleteFromFile(profile); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (s *Store) deleteFromFile(profile string) error {
	keys, err := s.readFile()
	if err != nil {
		return err
	}
	if _, ok := keys[profile]; !ok {
		return nil
	}
	delete(keys, profile)
	if len(keys) == 0 {
		err := os.Remove(s.file)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return s.writeFile(keys)
}

// ErrInsecurePermissions refuses a credentials file others can read.
var ErrInsecurePermissions = errors.New("credentials file is readable by other users")

// readFile reads the fallback file: {"profile": {"key": "…", "origin": "…"}}, or a bare key string
// per profile as written by older versions.
func (s *Store) readFile() (map[string]Entry, error) {
	keys := map[string]Entry{}
	st, err := os.Stat(s.file)
	if errors.Is(err, os.ErrNotExist) {
		return keys, nil
	}
	if err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%w: %s (mode %o); run: chmod 600 %s", ErrInsecurePermissions, s.file, st.Mode().Perm(), s.file)
	}
	b, err := os.ReadFile(s.file)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", s.file, err)
	}
	for profile, v := range raw {
		var e Entry
		var err error
		if v = bytes.TrimSpace(v); len(v) > 0 && v[0] == '"' {
			err = json.Unmarshal(v, &e.Key)
		} else {
			err = json.Unmarshal(v, &e)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: the entry of profile %q is not valid: %w", s.file, profile, err)
		}
		keys[profile] = e
	}
	return keys, nil
}

func (s *Store) writeFile(keys map[string]Entry) error {
	if err := os.MkdirAll(filepath.Dir(s.file), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(s.file, append(b, '\n'), 0o600)
}

// withTimeout bounds a keychain call: a locked Secret Service can block forever waiting for an
// unlock prompt nobody will answer.
func (s *Store) withTimeout(fn func() (string, error)) (string, error) {
	type result struct {
		v   string
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := fn()
		ch <- result{v, err}
	}()
	t := time.NewTimer(s.timeout)
	defer t.Stop()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-t.C:
		return "", errors.New("the keychain did not answer in time")
	}
}
