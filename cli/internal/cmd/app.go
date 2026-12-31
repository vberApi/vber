// Package cmd implements the vber command tree.
package cmd

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/build"
	"go.vber.ai/cli/internal/config"
	"go.vber.ai/cli/internal/credentials"
	"go.vber.ai/cli/internal/ui"
)

// App carries the process environment into the commands; tests construct it with buffers, a fake
// environment and an in-memory keyring.
type App struct {
	Stdin    io.Reader
	Stdout   io.Writer
	Stderr   io.Writer
	Getenv   func(string) string
	Term     ui.Terminal
	HTTP     *http.Client        // API client (nil: default)
	Transfer *http.Client        // uploads and downloads (nil: default, never carries the key)
	Keyring  credentials.Keyring // nil: the OS keychain unless VBER_NO_KEYRING is set
	Now      func() time.Time
	// PollInterval is the first delay between task polls (default 1 s, growing to 4 s).
	PollInterval time.Duration
	// pollPatience replaces the constant of that name in tests.
	pollPatience time.Duration

	opts struct {
		profile string
		baseURL string
		json    bool
		noColor bool
		quiet   bool
		debug   bool
	}
	cfgDir string
	cfg    *config.File
	creds  *credentials.Store
	// keyClient is the client of the last key the command used: an error names no key, so a
	// scope_not_allowed hint asks this one what it is (errors.go scopeHint).
	keyClient *api.Client
	// limit is the max_cost_estimate of the command's requests (spend.go), named by a max_cost_estimate_exceeded hint.
	limit estimateLimit
	// stdin buffers standard input for prompts and the chat REPL alike (spend.go stdinReader).
	stdin *bufio.Reader
}

func (a *App) env(name string) string { return a.Getenv(brand.EnvPrefix + name) }

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// setup loads the configuration once per invocation.
func (a *App) setup() error {
	a.applyOpts()
	if a.cfg != nil {
		return a.setupProfile()
	}
	dir, err := config.Dir(a.Getenv)
	if err != nil {
		return err
	}
	a.cfgDir = dir
	cfg, err := config.Load(dir)
	if err != nil {
		return err
	}
	a.cfg = cfg
	ring := a.Keyring
	if ring == nil {
		ring = credentials.OSKeyring()
	}
	if v := a.env("NO_KEYRING"); v != "" && v != "0" && v != "false" {
		ring = nil
	}
	a.creds = credentials.New(dir, ring)
	return a.setupProfile()
}

// applyOpts applies flags that change rendering (called again after late flag parsing).
func (a *App) applyOpts() {
	if a.opts.noColor {
		a.Term.Out = ui.Style{}
		a.Term.Err = ui.Style{}
	}
}

func (a *App) setupProfile() error {
	name := a.opts.profile
	if name == "" {
		name = a.env("PROFILE")
	}
	if name != "" {
		if err := config.ValidateProfileName(name); err != nil {
			return usageErr(err.Error())
		}
	}
	return nil
}

func (a *App) profileName() string {
	switch {
	case a.opts.profile != "":
		return a.opts.profile
	case a.env("PROFILE") != "":
		return a.env("PROFILE")
	}
	return a.cfg.Current()
}

func (a *App) profile() *config.Profile { return a.cfg.Profile(a.profileName()) }

func (a *App) baseURL() string {
	switch {
	case a.opts.baseURL != "":
		return a.opts.baseURL
	case a.env("BASE_URL") != "":
		return a.env("BASE_URL")
	}
	return a.profileBaseURL(a.profileName())
}

// baseURLSource names where baseURL() comes from, for messages.
func (a *App) baseURLSource() string {
	switch {
	case a.opts.baseURL != "":
		return "--base-url"
	case a.env("BASE_URL") != "":
		return brand.EnvPrefix + "BASE_URL"
	}
	return "profile"
}

// profileBaseURL is a profile's own base URL: its base_url setting, else the default.
func (a *App) profileBaseURL(name string) string {
	if b := a.cfg.Profile(name).BaseURL; b != "" {
		return b
	}
	return build.DefaultBaseURL
}

func (a *App) locale() string {
	if v := a.env("LOCALE"); v != "" {
		return v
	}
	return a.profile().Locale
}

// jsonOut reports machine-readable output: --json, VBER_OUTPUT=json or the profile's output.
func (a *App) jsonOut() bool {
	if a.opts.json {
		return true
	}
	if v := a.env("OUTPUT"); v != "" {
		return v == "json"
	}
	return a.profile().Output == "json"
}

// apiKey resolves the key: VBER_API_KEY first (CI, agents), then the profile's stored key —
// which is only returned when the API this command talks to is the one the key was logged in for.
// A --base-url, VBER_BASE_URL or edited base_url naming another origin gets a keyOriginError,
// never the key: the variable may come from a project's .envrc or a pasted command.
func (a *App) apiKey() (string, credentials.Source, error) {
	if k := strings.TrimSpace(a.env("API_KEY")); k != "" {
		return k, credentials.SourceEnv, nil
	}
	profile := a.profileName()
	e, src, err := a.storedKey(profile)
	if err != nil {
		return "", src, err
	}
	target, err := api.Origin(a.baseURL())
	if err != nil {
		return "", src, usageErr(err.Error())
	}
	if target != e.Origin {
		return "", src, &keyOriginError{profile: profile, keyOrigin: e.Origin, target: target, via: a.baseURLSource()}
	}
	return e.Key, src, nil
}

// storedKey reads a profile's stored entry. An entry stored before keys were bound to an origin is
// bound now to the profile's own base URL (not an override in effect for this command) and
// rewritten in place, so later overrides cannot claim it.
func (a *App) storedKey(profile string) (credentials.Entry, credentials.Source, error) {
	e, src, err := a.creds.Get(profile)
	if err != nil || e.Origin != "" {
		return e, src, err
	}
	origin, err := api.Origin(a.profileBaseURL(profile))
	if err != nil {
		return credentials.Entry{}, src, usageErr(err.Error())
	}
	e.Origin = origin
	_ = a.creds.Rewrite(profile, src, e) // best effort: the binding is recomputed identically next time
	return e, src, nil
}

func (a *App) newClient(key string) (*api.Client, error) {
	var dbg io.Writer
	if a.opts.debug {
		dbg = a.Stderr
	}
	allow := a.env("ALLOW_INSECURE_HTTP")
	c, err := api.New(api.Options{
		BaseURL: a.baseURL(), APIKey: key, HTTP: a.HTTP, UserAgent: build.UserAgent(), Debug: dbg,
		AllowInsecure: allow != "" && allow != "0" && allow != "false",
	})
	if err != nil {
		return nil, usageErr(err.Error())
	}
	if key != "" {
		a.keyClient = c
	}
	return c, nil
}

// client returns an authenticated client; anonymous=true tolerates a missing key (catalogue calls).
func (a *App) client(anonymous bool) (*api.Client, error) {
	key, _, err := a.apiKey()
	if err != nil {
		var ko *keyOriginError
		switch {
		case anonymous && (errors.Is(err, credentials.ErrNotFound) || errors.As(err, &ko)):
			// Public catalogue calls go out without a key rather than with one meant for another API.
			key = ""
		case errors.Is(err, credentials.ErrNotFound):
			return nil, &notLoggedInError{profile: a.profileName()}
		default:
			return nil, err
		}
	}
	return a.newClient(key)
}

func (a *App) transfer() *http.Client {
	if a.Transfer != nil {
		return a.Transfer
	}
	return api.TransferClient()
}

// out / errs style stdout and stderr.
func (a *App) out() ui.Style  { return a.Term.Out }
func (a *App) errs() ui.Style { return a.Term.Err }

// tableWidth is the width tables may use on stdout: the terminal width, or unlimited when piped.
func (a *App) tableWidth() int {
	if !a.Term.StdoutTTY {
		return 0
	}
	return a.Term.Width()
}

// live starts a status line on stderr (silent when stderr is not a terminal or with --quiet).
func (a *App) live(text string) *ui.Live {
	return ui.NewLive(a.Stderr, a.errs(), a.Term.StderrTTY && !a.opts.quiet, a.Term.Width, text)
}

// note prints a secondary line on stderr unless --quiet or --json: with --json, stderr is for the
// JSON error alone.
func (a *App) note(format string, args ...any) {
	if a.opts.quiet || a.jsonOutSafe() {
		return
	}
	fmt.Fprintf(a.Stderr, "  "+format+"\n", args...)
}

// success prints a ✓ line on stderr unless --quiet or --json (see note).
func (a *App) success(format string, args ...any) {
	if a.opts.quiet || a.jsonOutSafe() {
		return
	}
	fmt.Fprintf(a.Stderr, "  %s %s\n", a.errs().Success(ui.GlyphOK), fmt.Sprintf(format, args...))
}

// warn prints a warning on stderr (shown even with --quiet).
func (a *App) warn(format string, args ...any) {
	fmt.Fprintf(a.Stderr, "  %s %s\n", a.errs().Warning(ui.GlyphWarn), fmt.Sprintf(format, args...))
}

// printJSON writes a value (or raw JSON bytes) to stdout, indented.
func (a *App) printJSON(v any) error {
	var buf bytes.Buffer
	switch x := v.(type) {
	case []byte:
		if err := json.Indent(&buf, x, "", "  "); err != nil {
			buf.Reset()
			buf.Write(x)
		}
	case json.RawMessage:
		if err := json.Indent(&buf, x, "", "  "); err != nil {
			buf.Reset()
			buf.Write(x)
		}
	default:
		enc := json.NewEncoder(&buf)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return err
		}
	}
	if b := buf.Bytes(); len(b) == 0 || b[len(b)-1] != '\n' {
		buf.WriteByte('\n')
	}
	_, err := a.Stdout.Write(buf.Bytes())
	return err
}

// text sanitises network text for a terminal stream; piped output is left untouched.
func (a *App) text(s string) string {
	if a.Term.StdoutTTY {
		return ui.Sanitize(s)
	}
	return s
}

func (a *App) println(s string) { fmt.Fprintln(a.Stdout, s) }
