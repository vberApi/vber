package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/build"
	"go.vber.ai/cli/internal/credentials"
	"go.vber.ai/cli/internal/ui"
)

func newAuthCmd(a *App) *cobra.Command {
	c := &cobra.Command{
		Use:   "auth",
		Short: "Log in, check and remove the stored API key",
	}
	c.AddCommand(newAuthLoginCmd(a), newAuthStatusCmd(a), newAuthLogoutCmd(a))
	return c
}

func newAuthLoginCmd(a *App) *cobra.Command {
	var withToken bool
	c := &cobra.Command{
		Use:   "login",
		Short: "Store an API key for this profile (in the OS keychain)",
		Long: `Store an API key for this profile. The key is checked against the API, then kept in the
OS keychain (a 0600 file when no keychain is available). It is never printed.`,
		Example: `
vber auth login
echo "$KEY" | vber auth login --with-token
vber auth login --profile staging --base-url https://api.staging.example.com`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			key, err := a.readKey(withToken)
			if err != nil {
				return err
			}
			if !strings.HasPrefix(key, brand.KeyPrefix) {
				return usageErrf("that does not look like an API key (keys start with %s)", brand.KeyPrefix)
			}
			client, err := a.newClient(key)
			if err != nil {
				return err
			}
			live := a.live("Checking the key")
			acct, _, err := client.GetAccount(cmd.Context())
			live.Stop()
			if err != nil {
				return err
			}
			profile := a.profileName()
			if a.opts.baseURL != "" {
				u, err := api.ParseBaseURL(a.opts.baseURL)
				if err != nil {
					return usageErr(err.Error())
				}
				a.cfg.Ensure(profile).BaseURL = u.String()
			} else {
				a.cfg.Ensure(profile)
			}
			if err := a.cfg.Save(); err != nil {
				return err
			}
			// The key is bound to the API it was just checked against; it is only ever sent there.
			origin, err := api.Origin(client.BaseURL())
			if err != nil {
				return usageErr(err.Error())
			}
			res, err := a.creds.Set(profile, credentials.Entry{Key: key, Origin: origin})
			if err != nil {
				return err
			}
			if res.Source == credentials.SourceFile {
				if errors.Is(res.FallbackReason, credentials.ErrKeychainDisabled) {
					a.note("%s", a.errs().Dim("keychain disabled; key stored in "+a.creds.FilePath()+" (mode 0600)"))
				} else {
					a.warn("no OS keychain available (%v); the key is stored in %s (mode 0600)", res.FallbackReason, a.creds.FilePath())
				}
			}
			if a.jsonOut() {
				return a.printJSON(map[string]any{
					"profile": profile, "base_url": client.BaseURL(), "storage": res.Source,
					"account": acct.ID, "key": map[string]any{"id": acct.Key.ID, "name": acct.Key.Name, "kind": acct.Key.Kind},
				})
			}
			st := a.errs()
			host := hostOf(client.BaseURL())
			kind := ""
			if acct.Key.Kind == "sandbox" {
				kind = " " + st.Warning("sandbox")
			}
			a.success("Logged in to %s %s key %s%s", st.Bold(host), st.Dim(ui.GlyphDot), st.Accent(ui.Sanitize(acct.Key.Name)), kind)
			a.note("%s %s %s %s %s", st.Dim("profile"), profile, st.Dim(ui.GlyphDot+" stored in"), res.Source, st.Dim(ui.GlyphDot+" "+acct.ID))
			if own, err := api.Origin(a.profileBaseURL(profile)); err == nil && own != origin {
				// Logged in through VBER_BASE_URL: the profile's own base_url is another API.
				a.note("%s", st.Dim("the key is only sent to "+origin+"; profile "+profile+" points at "+own+
					" (set it with: "+brand.Binary+" config set base_url "+client.BaseURL()+")"))
			}
			if env := a.env("API_KEY"); env != "" {
				a.warn("%sAPI_KEY is set and takes precedence over the stored key", brand.EnvPrefix)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&withToken, "with-token", false, "read the key from standard input")
	return c
}

// readKey reads the key from stdin (--with-token or a pipe) or prompts without echo.
func (a *App) readKey(withToken bool) (string, error) {
	if withToken || !a.Term.StdinTTY {
		if !withToken && !a.Term.StdinTTY && a.Stdin == nil {
			return "", usageErr("no terminal to prompt on; pipe the key with --with-token")
		}
		line, err := bufio.NewReader(io.LimitReader(a.Stdin, 4096)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		key := strings.TrimSpace(line)
		if key == "" {
			return "", usageErr("no key on standard input")
		}
		return key, nil
	}
	st := a.errs()
	if a.baseURL() == build.DefaultBaseURL {
		fmt.Fprintf(a.Stderr, "  %s\n", st.Dim("Create a key in the console: ")+st.Link(strings.TrimRight(build.ConsoleURL, "/")+"/keys"))
	} else {
		fmt.Fprintf(a.Stderr, "  %s\n", st.Dim("Create a key under API keys in the console of "+hostOf(a.baseURL())))
	}
	fmt.Fprintf(a.Stderr, "  %s Paste your API key %s ", st.Accent("?"), st.Dim("(input hidden)"))
	key, err := ui.ReadSecret(a.Stdin)
	fmt.Fprintln(a.Stderr)
	if err != nil {
		return "", err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", usageErr("no key entered")
	}
	return key, nil
}

func newAuthStatusCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show which key this profile uses and whether it works",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			key, source, err := a.apiKey()
			if errors.Is(err, credentials.ErrNotFound) {
				return &notLoggedInError{profile: a.profileName()}
			}
			if err != nil {
				return err
			}
			client, err := a.newClient(key)
			if err != nil {
				return err
			}
			acct, _, err := client.GetAccount(cmd.Context())
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(map[string]any{
					"logged_in": true, "profile": a.profileName(), "base_url": client.BaseURL(), "source": source,
					"account": map[string]any{"id": acct.ID, "status": acct.Status},
					"key":     map[string]any{"id": acct.Key.ID, "name": acct.Key.Name, "kind": acct.Key.Kind, "scopes": acct.Key.Scopes},
				})
			}
			st := a.out()
			var kv ui.KV
			kv.Add("Profile", a.profileName())
			kv.Add("API", client.BaseURL())
			kv.Add("Key", st.Accent(ui.Sanitize(acct.Key.Name))+"  "+st.Dim(acct.Key.ID))
			kv.Add("Kind", acct.Key.Kind+st.Dim("  "+ui.GlyphDot+"  "+strings.Join(acct.Key.Scopes, ", ")))
			kv.Add("Stored in", string(source))
			kv.Add("Account", acct.ID+"  "+st.Status(acct.Status))
			fmt.Fprintln(a.Stdout, "  "+st.Success(ui.GlyphOK)+" "+st.Bold("Logged in"))
			return kv.Render(a.Stdout, st, "    ")
		},
	}
}

func newAuthLogoutCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove the stored key of this profile",
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			profile := a.profileName()
			removed, err := a.creds.Delete(profile)
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(map[string]any{"profile": profile, "removed": removed})
			}
			if removed {
				a.success("Removed the key of profile %s", profile)
			} else {
				a.note("No key was stored for profile %s", profile)
			}
			if a.env("API_KEY") != "" {
				a.warn("%sAPI_KEY is still set in this environment", brand.EnvPrefix)
			}
			return nil
		},
	}
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}
