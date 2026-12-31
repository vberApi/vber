// Package config stores the CLI's profiles (base URL, output preference) in a small JSON file in
// the user's configuration directory. API keys are never stored here (see package credentials).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/ui"
)

// DefaultProfile is used when no profile was chosen.
const DefaultProfile = "default"

// formerLimitKey (surface:former-name) is what max_cost_estimate was called before 0.4.0.
const formerLimitKey = "max_" + "cost"

// Profile holds per-environment settings.
type Profile struct {
	BaseURL string `json:"base_url,omitempty"`
	Output  string `json:"output,omitempty"` // "table" (default) or "json"
	Locale  string `json:"locale,omitempty"` // "en" or "zh-TW": language of model descriptions
	// MaxCostEstimate limits the cost estimate of every run and quote of the profile (USD, 4 decimals) unless --max-cost-estimate or
	// VBER_MAX_COST_ESTIMATE says otherwise.
	MaxCostEstimate string `json:"max_cost_estimate,omitempty"`
	// LegacyMaxCost (surface:former-name) is the same setting under the name it had before 0.4.0. Load carries
	// it over, so a limit set with an older release keeps refusing dearer requests; never written.
	LegacyMaxCost string `json:"max_cost,omitempty"`
	// ConfirmAbove is the estimate (USD) from which an interactive run asks before it starts;
	// empty means DefaultConfirmAbove, "0.0000" asks before every run.
	ConfirmAbove string `json:"confirm_above,omitempty"`
}

// DefaultConfirmAbove is the confirmation threshold of a profile that sets none.
const DefaultConfirmAbove = "0.1000"

// File is the configuration file.
type File struct {
	CurrentProfile string              `json:"current_profile,omitempty"`
	Profiles       map[string]*Profile `json:"profiles,omitempty"`

	path string
}

// Keys lists the settable profile keys with a short description.
var Keys = []struct{ Name, Help string }{
	{"base_url", "API base URL, e.g. https://api.example.com"},
	{"output", "default output format: table or json"},
	{"locale", "language of model descriptions: en or zh-TW"},
	{"max_cost_estimate", "limit on the cost estimate of every run in USD, e.g. 1.0000 (--max-cost-estimate overrides it)"},
	{"confirm_above", "interactive runs estimated at or above this many USD ask first (default " + DefaultConfirmAbove + ")"},
}

// Dir returns the configuration directory: $VBER_CONFIG_DIR, else $XDG_CONFIG_HOME/vber,
// else ~/.config/vber (%AppData%\vber on Windows).
func Dir(getenv func(string) string) (string, error) {
	if d := getenv(brand.EnvPrefix + "CONFIG_DIR"); d != "" {
		return d, nil
	}
	if runtime.GOOS == "windows" {
		if d := getenv("AppData"); d != "" {
			return filepath.Join(d, brand.ConfigDirName), nil
		}
	}
	if d := getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, brand.ConfigDirName), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot locate the home directory: %w", err)
	}
	return filepath.Join(home, ".config", brand.ConfigDirName), nil
}

// Load reads dir/config.json; a missing file is an empty configuration.
func Load(dir string) (*File, error) {
	f := &File{path: filepath.Join(dir, "config.json"), Profiles: map[string]*Profile{}}
	b, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, f); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", f.path, err)
	}
	if f.Profiles == nil {
		f.Profiles = map[string]*Profile{}
	}
	for _, p := range f.Profiles {
		if p == nil {
			continue
		}
		if p.MaxCostEstimate == "" {
			p.MaxCostEstimate = p.LegacyMaxCost
		}
		p.LegacyMaxCost = ""
	}
	return f, nil
}

// Path is the file location.
func (f *File) Path() string { return f.path }

// Current returns the active profile name.
func (f *File) Current() string {
	if f.CurrentProfile == "" {
		return DefaultProfile
	}
	return f.CurrentProfile
}

// Profile returns the named profile, or an empty one.
func (f *File) Profile(name string) *Profile {
	if p, ok := f.Profiles[name]; ok && p != nil {
		return p
	}
	return &Profile{}
}

// Ensure returns the named profile, creating it.
func (f *File) Ensure(name string) *Profile {
	p, ok := f.Profiles[name]
	if !ok || p == nil {
		p = &Profile{}
		f.Profiles[name] = p
	}
	return p
}

// Names lists the profiles (the default one always exists).
func (f *File) Names() []string {
	seen := map[string]bool{DefaultProfile: true}
	names := []string{DefaultProfile}
	for n := range f.Profiles {
		if !seen[n] {
			names = append(names, n)
			seen[n] = true
		}
	}
	sort.Strings(names[1:])
	return names
}

// ValidateProfileName keeps names usable as keychain accounts and file keys.
func ValidateProfileName(name string) error {
	if name == "" || len(name) > 64 {
		return errors.New("a profile name has 1 to 64 characters")
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' && r != '.' {
			return fmt.Errorf("invalid profile name %q: use letters, digits, '-', '_' and '.'", name)
		}
	}
	return nil
}

// Get reads a key of a profile.
func (p *Profile) Get(key string) (string, error) {
	switch key {
	case "base_url":
		return p.BaseURL, nil
	case "output":
		return p.Output, nil
	case "locale":
		return p.Locale, nil
	case "max_cost_estimate":
		return p.MaxCostEstimate, nil
	case "confirm_above":
		return p.ConfirmAbove, nil
	}
	return "", unknownKey(key)
}

// Set validates and writes a key of a profile ("" clears it).
func (p *Profile) Set(key, value string) error {
	value = strings.TrimSpace(value)
	switch key {
	case "base_url":
		p.BaseURL = strings.TrimRight(value, "/")
	case "output":
		if value != "" && value != "table" && value != "json" {
			return fmt.Errorf("output must be table or json, not %q", value)
		}
		p.Output = value
	case "locale":
		if value != "" && value != "en" && value != "zh-TW" {
			return fmt.Errorf("locale must be en or zh-TW, not %q", value)
		}
		p.Locale = value
	case "max_cost_estimate", "confirm_above":
		if value != "" {
			usd, n, err := ui.ParseLimit(value)
			if err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			if n <= 0 && key == "max_cost_estimate" {
				return errors.New("max_cost_estimate must be above 0 (unset it to remove the limit)")
			}
			value = usd
		}
		if key == "max_cost_estimate" {
			p.MaxCostEstimate = value
		} else {
			p.ConfirmAbove = value
		}
	default:
		return unknownKey(key)
	}
	return nil
}

func unknownKey(key string) error {
	names := make([]string, len(Keys))
	for i, k := range Keys {
		names[i] = k.Name
	}
	if key == formerLimitKey {
		return fmt.Errorf("%s was renamed max_cost_estimate: it limits the cost estimate, not the charge", key)
	}
	return fmt.Errorf("unknown key %q (keys: %s)", key, strings.Join(names, ", "))
}

// Save writes the file atomically with owner-only permissions.
func (f *File) Save() error {
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for n, p := range f.Profiles {
		if p == nil {
			f.Profiles[n] = &Profile{}
		}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(f.path, append(b, '\n'), 0o600)
}

// WriteFileAtomic writes data to a temporary file in the same directory and renames it into place.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(perm); err != nil && runtime.GOOS != "windows" {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
