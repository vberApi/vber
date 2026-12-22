package cmd

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/build"
	"go.vber.ai/cli/internal/exitcode"
	"go.vber.ai/cli/internal/ui"
)

// Execute runs the CLI and returns the process exit code.
func Execute(ctx context.Context, a *App, args []string) int {
	root := NewRoot(a) //nolint:contextcheck // cobra passes ctx to every command and completion through ExecuteContext
	root.SetArgs(args)
	if len(args) > 0 && (args[0] == cobra.ShellCompRequestCmd || args[0] == cobra.ShellCompNoDescRequestCmd) {
		plainUsages(root)
	}
	err := root.ExecuteContext(ctx)
	if err == nil {
		return exitcode.OK
	}
	code := classify(err)
	if ctx.Err() != nil && code != exitcode.Interrupted {
		code = exitcode.Interrupted
	}
	a.reportError(ctx, err, code)
	return code
}

// plainUsages drops the backticks that mark a flag's value name for --help ("API base `url`"): shell
// completion shows the usage text as it is.
func plainUsages(c *cobra.Command) {
	plain := func(f *pflag.Flag) { _, f.Usage = pflag.UnquoteUsage(f) }
	c.PersistentFlags().VisitAll(plain)
	c.Flags().VisitAll(plain)
	for _, sub := range c.Commands() {
		plainUsages(sub)
	}
}

// NewRoot builds the command tree.
func NewRoot(a *App) *cobra.Command {
	root := &cobra.Command{
		Use:           brand.Binary,
		Short:         brand.Name + " — one API for video, image, audio and text models",
		Version:       build.Current().Version,
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(*cobra.Command, []string) error {
			return a.setup()
		},
		CompletionOptions: cobra.CompletionOptions{HiddenDefaultCmd: false},
	}
	root.SetIn(a.Stdin)
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)
	root.SetVersionTemplate(brand.Binary + " {{.Version}}\n")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageErr(err.Error()) })

	pf := root.PersistentFlags()
	pf.StringVar(&a.opts.profile, "profile", "", "configuration profile `name` ($"+brand.EnvPrefix+"PROFILE)")
	pf.StringVar(&a.opts.baseURL, "base-url", "", "API base `url` ($"+brand.EnvPrefix+"BASE_URL)")
	pf.BoolVar(&a.opts.json, "json", false, "machine-readable JSON output ($"+brand.EnvPrefix+"OUTPUT=json)")
	pf.BoolVar(&a.opts.noColor, "no-color", false, "disable colour ($NO_COLOR)")
	pf.BoolVarP(&a.opts.quiet, "quiet", "q", false, "print only results, no progress or notes")
	pf.BoolVar(&a.opts.debug, "debug", false, "log HTTP requests to stderr (never the API key)")

	root.AddGroup(
		&cobra.Group{ID: "gen", Title: "Generate"},
		&cobra.Group{ID: "explore", Title: "Explore"},
		&cobra.Group{ID: "account", Title: "Account"},
		&cobra.Group{ID: "setup", Title: "Setup"},
	)
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("gen", newRunCmd(a), newQuoteCmd(a), newTasksCmd(a))
	add("explore", newModelsCmd(a))
	add("account", newAccountCmd(a), newUsageCmd(a), newFilesCmd(a), newWebhooksCmd(a))
	add("setup", newAuthCmd(a), newConfigCmd(a), newVersionCmd(a))
	root.SetHelpCommandGroupID("setup")
	root.SetCompletionCommandGroupID("setup")
	add("setup", newExitCodesHelp(a))

	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		a.renderHelp(c)
	})
	root.SetUsageFunc(func(c *cobra.Command) error {
		a.renderHelp(c)
		return nil
	})
	return root
}

// renderHelp prints a calm, aligned help page: description, usage, commands by group, flags.
func (a *App) renderHelp(c *cobra.Command) {
	st := a.out()
	w := a.Stdout
	if c.Long != "" {
		fmt.Fprintln(w, strings.TrimSpace(c.Long))
	} else if c.Short != "" {
		fmt.Fprintln(w, c.Short)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, st.Bold("Usage"))
	if c.Runnable() {
		fmt.Fprintln(w, "  "+c.UseLine())
	}
	if c.HasAvailableSubCommands() {
		fmt.Fprintln(w, "  "+c.CommandPath()+" <command>")
	}
	if c.Example != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, st.Bold("Examples"))
		for _, l := range strings.Split(strings.Trim(c.Example, "\n"), "\n") {
			l = strings.TrimSpace(l)
			switch {
			case strings.HasPrefix(l, "#"):
				fmt.Fprintln(w, "  "+st.Dim(l))
			case l != "":
				fmt.Fprintln(w, "  "+st.Dim("$")+" "+l)
			default:
				fmt.Fprintln(w)
			}
		}
	}
	if c.HasAvailableSubCommands() {
		subs := c.Commands()
		width := 0
		for _, s := range subs {
			if s.IsAvailableCommand() && len(s.Name()) > width {
				width = len(s.Name())
			}
		}
		printGroup := func(title, id string) {
			var lines []string
			for _, s := range subs {
				if s.IsAvailableCommand() && s.GroupID == id {
					lines = append(lines, "  "+st.Accent(ui.Pad(s.Name(), width))+"   "+s.Short)
				}
			}
			if len(lines) > 0 {
				fmt.Fprintln(w)
				fmt.Fprintln(w, st.Bold(title))
				for _, l := range lines {
					fmt.Fprintln(w, l)
				}
			}
		}
		for _, g := range c.Groups() {
			printGroup(g.Title, g.ID)
		}
		printGroup("Commands", "")
	}
	if fs := c.LocalNonPersistentFlags(); fs.HasAvailableFlags() {
		fmt.Fprintln(w)
		fmt.Fprintln(w, st.Bold("Flags"))
		fmt.Fprint(w, flagUsages(fs, st))
	}
	if fs := c.InheritedFlags(); fs.HasAvailableFlags() || c == c.Root() {
		if c == c.Root() {
			fs = c.PersistentFlags()
		}
		fmt.Fprintln(w)
		fmt.Fprintln(w, st.Bold("Global flags"))
		fmt.Fprint(w, flagUsages(fs, st))
	}
	if c.HasAvailableSubCommands() {
		fmt.Fprintln(w)
		fmt.Fprintln(w, st.Dim("Run '"+c.CommandPath()+" <command> --help' for details. Exit codes: '"+brand.Binary+" exit-codes'."))
	}
}

// flagUsages renders flags as aligned "  -s, --name type   description" lines.
func flagUsages(fs *pflag.FlagSet, st ui.Style) string {
	type row struct{ left, help string }
	var rows []row
	width := 0
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		left := "    "
		if f.Shorthand != "" {
			left = "-" + f.Shorthand + ", "
		}
		left += "--" + f.Name
		name, usage := pflag.UnquoteUsage(f)
		if name != "" && f.Value.Type() != "bool" {
			left += " " + name
		}
		if f.DefValue != "" && f.DefValue != "false" && f.DefValue != "[]" && f.DefValue != "0" && f.DefValue != "0s" {
			usage += st.Dim(" (default " + f.DefValue + ")")
		}
		rows = append(rows, row{left, usage})
		if l := ui.Width(left); l > width {
			width = l
		}
	})
	var b strings.Builder
	for _, r := range rows {
		b.WriteString("  " + ui.Pad(r.left, width) + "   " + r.help + "\n")
	}
	return b.String()
}

func newVersionCmd(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Show the CLI version",
		Args:  noArgs,
		RunE: func(*cobra.Command, []string) error {
			info := build.Current()
			if a.jsonOut() {
				return a.printJSON(info)
			}
			line := brand.Binary + " " + info.Version
			if info.Commit != "" {
				line += " (" + info.Commit + ")"
			}
			a.println(line)
			a.println(a.out().Dim(fmt.Sprintf("%s %s/%s", info.Go, info.OS, info.Arch)))
			return nil
		},
	}
}

func newExitCodesHelp(a *App) *cobra.Command {
	return &cobra.Command{
		GroupID: "setup",
		Use:     "exit-codes",
		Short:   "List the exit codes and what they mean",
		Args:    noArgs,
		RunE: func(*cobra.Command, []string) error {
			if a.jsonOut() {
				return a.printJSON(exitcode.Table)
			}
			t := ui.Table{Columns: []ui.Column{{Title: "Code", Align: ui.Right}, {Title: "Name"}, {Title: "Meaning", Flex: true, Min: 20}}}
			for _, r := range exitcode.Table {
				t.Add(fmt.Sprint(r.Code), r.Name, r.Meaning)
			}
			return t.Render(a.Stdout, a.out(), a.tableWidth(), "  ")
		},
	}
}

// Argument validators that report usage errors (exit code 2).
func noArgs(c *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usageErrf("%s takes no arguments (got %q)", c.CommandPath(), strings.Join(args, " "))
	}
	return nil
}

func exactArgs(n int, what string) cobra.PositionalArgs {
	return func(c *cobra.Command, args []string) error {
		if len(args) != n {
			return usageHint(fmt.Sprintf("%s expects %s", c.CommandPath(), what), "usage: "+c.UseLine())
		}
		return nil
	}
}
