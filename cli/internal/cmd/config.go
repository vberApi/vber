package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/build"
	"go.vber.ai/cli/internal/config"
	"go.vber.ai/cli/internal/ui"
)

func newConfigCmd(a *App) *cobra.Command {
	c := &cobra.Command{
		Use:   "config",
		Short: "Profiles, base URL, output and spending defaults",
		Long: `Profiles keep separate settings and keys, e.g. production and staging. Settings apply to
the current profile (or --profile). Keys: base_url, output (table|json), locale (en|zh-TW),
max_cost_estimate (USD limit on the estimate of every run) and confirm_above (USD estimate from which interactive runs ask).`,
		Example: `
vber config set base_url https://api.staging.example.com --profile staging
vber config use staging
vber config set max_cost_estimate 2.00
vber config list`,
	}
	c.AddCommand(newConfigListCmd(a), newConfigGetCmd(a), newConfigSetCmd(a), newConfigUnsetCmd(a),
		newConfigUseCmd(a), newConfigProfilesCmd(a), newConfigDeleteCmd(a))
	return c
}

func newConfigListCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "Show the settings of the current profile",
		Args:    noArgs,
		RunE: func(*cobra.Command, []string) error {
			name := a.profileName()
			p := a.profile()
			effective := map[string]string{"base_url": a.baseURL()}
			if a.jsonOut() {
				return a.printJSON(map[string]any{"profile": name, "path": a.cfg.Path(), "settings": p, "effective_base_url": effective["base_url"]})
			}
			st := a.out()
			fmt.Fprintf(a.Stdout, "  %s %s\n", st.Bold("Profile"), st.Accent(name))
			var kv ui.KV
			for _, k := range config.Keys {
				v, _ := p.Get(k.Name)
				shown := v
				if v == "" {
					shown = st.Dim("(not set)")
					switch k.Name {
					case "base_url":
						shown = st.Dim(effective["base_url"] + " (default)")
					case "confirm_above":
						shown = st.Dim(config.DefaultConfirmAbove + " (default)")
					}
				}
				kv.Add(k.Name, shown)
			}
			if err := kv.Render(a.Stdout, st, "    "); err != nil {
				return err
			}
			fmt.Fprintln(a.Stdout, "  "+st.Dim(a.cfg.Path()))
			return nil
		},
	}
}

func newConfigGetCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:               "get <key>",
		Short:             "Print one setting (base_url shows the effective value)",
		Args:              exactArgs(1, "one key"),
		ValidArgsFunction: completeConfigKeys,
		RunE: func(_ *cobra.Command, args []string) error {
			v, err := a.profile().Get(args[0])
			if err != nil {
				return usageErr(err.Error())
			}
			if args[0] == "base_url" {
				v = a.baseURL()
			}
			if a.jsonOut() {
				return a.printJSON(map[string]string{args[0]: v})
			}
			a.println(v)
			return nil
		},
	}
}

func newConfigSetCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:               "set <key> <value>",
		Short:             "Change a setting of the current profile",
		Args:              exactArgs(2, "a key and a value"),
		ValidArgsFunction: completeConfigKeys,
		RunE: func(_ *cobra.Command, args []string) error {
			key, value := args[0], args[1]
			if key == "base_url" {
				u, err := api.ParseBaseURL(value)
				if err != nil {
					return usageErr(err.Error())
				}
				if u.Scheme == "http" && !api.IsLoopbackHost(u.Hostname()) {
					a.warn("plain HTTP: keys are only sent there with %sALLOW_INSECURE_HTTP=1", brand.EnvPrefix)
				}
				value = u.String()
			}
			name := a.profileName()
			stored := a.boundKeyOrigin(name, key)
			if err := a.cfg.Ensure(name).Set(key, value); err != nil {
				return usageErr(err.Error())
			}
			if err := a.cfg.Save(); err != nil {
				return err
			}
			if a.jsonOut() {
				a.warnKeyOrigin(name, stored)
				return a.printJSON(map[string]string{"profile": name, key: value})
			}
			a.success("%s = %s %s", key, value, a.errs().Dim("(profile "+name+")"))
			a.warnKeyOrigin(name, stored)
			return nil
		},
	}
}

func newConfigUnsetCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:               "unset <key>",
		Short:             "Reset a setting to its default",
		Args:              exactArgs(1, "one key"),
		ValidArgsFunction: completeConfigKeys,
		RunE: func(_ *cobra.Command, args []string) error {
			name := a.profileName()
			stored := a.boundKeyOrigin(name, args[0])
			if err := a.cfg.Ensure(name).Set(args[0], ""); err != nil {
				return usageErr(err.Error())
			}
			if err := a.cfg.Save(); err != nil {
				return err
			}
			if a.jsonOut() {
				a.warnKeyOrigin(name, stored)
				return a.printJSON(map[string]any{"profile": name, "unset": args[0]})
			}
			a.success("%s reset %s", args[0], a.errs().Dim("(profile "+name+")"))
			a.warnKeyOrigin(name, stored)
			return nil
		},
	}
}

func newConfigUseCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:               "use <profile>",
		Short:             "Make a profile the current one (created when new)",
		Args:              exactArgs(1, "one profile name"),
		ValidArgsFunction: a.completeProfiles,
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			if err := config.ValidateProfileName(name); err != nil {
				return usageErr(err.Error())
			}
			_, existed := a.cfg.Profiles[name]
			a.cfg.Ensure(name)
			a.cfg.CurrentProfile = name
			if err := a.cfg.Save(); err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(map[string]any{"current_profile": name, "created": !existed && name != config.DefaultProfile})
			}
			a.success("Now using profile %s", a.errs().Accent(name))
			if _, _, err := a.creds.Get(name); err != nil {
				a.note("%s", a.errs().Dim("no key stored yet: "+brand.Binary+" auth login"))
			}
			return nil
		},
	}
}

func newConfigProfilesCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "profiles",
		Short: "List profiles",
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			current := a.profileName()
			type row struct {
				Name    string `json:"name"`
				Current bool   `json:"current"`
				BaseURL string `json:"base_url"`
				Key     bool   `json:"has_key"`
				// KeyFor is the API the stored key belongs to, when that is not BaseURL: the key is
				// not sent there.
				KeyFor string `json:"key_for,omitempty"`
			}
			var rows []row
			for _, n := range a.cfg.Names() {
				base := a.cfg.Profile(n).BaseURL
				if base == "" {
					base = build.DefaultBaseURL
				}
				r := row{Name: n, Current: n == current, BaseURL: base}
				if e, _, err := a.creds.Get(n); err == nil {
					r.Key = true
					if target, err := api.Origin(base); e.Origin != "" && (err != nil || target != e.Origin) {
						r.KeyFor = e.Origin
					}
				}
				rows = append(rows, r)
			}
			if a.jsonOut() {
				return a.printJSON(rows)
			}
			st := a.out()
			t := ui.Table{Columns: []ui.Column{{Title: ""}, {Title: "Profile"}, {Title: "Base URL", Flex: true, Min: 16}, {Title: "Key"}}}
			for _, r := range rows {
				mark, name := " ", r.Name
				if r.Current {
					mark, name = st.Accent("●"), st.Bold(r.Name)
				}
				key := st.Dim("—")
				switch {
				case r.KeyFor != "":
					key = "for " + r.KeyFor
				case r.Key:
					key = st.Success(ui.GlyphOK)
				}
				t.Add(mark, name, r.BaseURL, key)
			}
			return t.Render(a.Stdout, st, a.tableWidth(), "")
		},
	}
}

func newConfigDeleteCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:               "delete <profile>",
		Short:             "Delete a profile and its stored key",
		Args:              exactArgs(1, "one profile name"),
		ValidArgsFunction: a.completeProfiles,
		RunE: func(_ *cobra.Command, args []string) error {
			name := args[0]
			if err := config.ValidateProfileName(name); err != nil {
				return usageErr(err.Error())
			}
			if _, ok := a.cfg.Profiles[name]; !ok && name != config.DefaultProfile {
				return usageErrf("no profile named %q", name)
			}
			if _, err := a.creds.Delete(name); err != nil {
				return err
			}
			delete(a.cfg.Profiles, name)
			if a.cfg.CurrentProfile == name {
				a.cfg.CurrentProfile = ""
			}
			if err := a.cfg.Save(); err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(map[string]any{"deleted": name})
			}
			a.success("Deleted profile %s and its key", name)
			return nil
		},
	}
}

// boundKeyOrigin returns, before base_url changes, the origin the profile's stored key is bound to
// (binding an older entry to the current base_url first, so the change cannot carry it along).
func (a *App) boundKeyOrigin(profile, key string) string {
	if key != "base_url" {
		return ""
	}
	e, _, err := a.storedKey(profile)
	if err != nil {
		return ""
	}
	return e.Origin
}

// warnKeyOrigin says, after base_url changed, that the stored key no longer applies (shown even
// with --quiet and --json, on stderr: the next command using the key would be refused).
func (a *App) warnKeyOrigin(profile, stored string) {
	if stored == "" {
		return
	}
	now, err := api.Origin(a.profileBaseURL(profile))
	if err != nil || now == stored {
		return
	}
	login := brand.Binary + " auth login"
	if profile != config.DefaultProfile {
		login += " --profile " + profile
	}
	a.warn("the stored key of profile %s is for %s and will not be sent to %s; log in again: %s", profile, stored, now, login)
}

func completeConfigKeys(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 {
		if args[0] == "output" && len(args) == 1 {
			return []cobra.Completion{"table", "json"}, cobra.ShellCompDirectiveNoFileComp
		}
		if args[0] == "locale" && len(args) == 1 {
			return []cobra.Completion{"en", "zh-TW"}, cobra.ShellCompDirectiveNoFileComp
		}
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	out := make([]cobra.Completion, len(config.Keys))
	for i, k := range config.Keys {
		out[i] = cobra.CompletionWithDesc(k.Name, k.Help)
	}
	return out, cobra.ShellCompDirectiveNoFileComp
}

func (a *App) completeProfiles(_ *cobra.Command, args []string, _ string) ([]cobra.Completion, cobra.ShellCompDirective) {
	if len(args) > 0 || a.setup() != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return a.cfg.Names(), cobra.ShellCompDirectiveNoFileComp
}
