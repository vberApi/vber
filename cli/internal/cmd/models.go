package cmd

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/schema"
	"go.vber.ai/cli/internal/ui"
)

func newModelsCmd(a *App) *cobra.Command {
	c := &cobra.Command{
		Use:     "models",
		Aliases: []string{"model"},
		Short:   "Browse models, parameters and prices",
	}
	c.AddCommand(newModelsListCmd(a), newModelsGetCmd(a))
	return c
}

var modalityOrder = map[string]int{"video": 0, "image": 1, "audio": 2, "3d": 3, "text": 4, "embedding": 5}

func newModelsListCmd(a *App) *cobra.Command {
	var modality, taskType string
	c := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List models with their starting prices",
		Example: `
vber models list
vber models list --modality video
vber models list --task-type image-to-video --json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := a.client(true)
			if err != nil {
				return err
			}
			list, res, err := client.ListModels(cmd.Context(), api.ListModelsParams{Modality: modality, TaskType: taskType, Locale: a.locale()})
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(res.Body)
			}
			models := list.Data
			sort.SliceStable(models, func(i, j int) bool {
				return modalityOrder[models[i].Modality] < modalityOrder[models[j].Modality]
			})
			if len(models) == 0 {
				a.note("No models match.")
				return nil
			}
			st := a.out()
			t := ui.Table{Columns: []ui.Column{
				{Title: "Model"}, {Title: "Type"}, {Title: "From", Align: ui.Right}, {Title: "", Glue: true}, {Title: "Name", Flex: true, Min: 12},
			}}
			for _, m := range models {
				name := a.text(m.DisplayName)
				for _, tag := range m.Tags {
					if tag == "new" {
						name += " " + st.Accent("new")
					}
				}
				if m.Status == "deprecated" {
					mark := "deprecated"
					if m.RetiresAt > 0 {
						mark += " " + ui.GlyphDot + " retires " + retiresAt(m.RetiresAt, false)
					}
					name += " " + st.Dim(mark)
				}
				amount, unit := fromPrice(st, m.Pricing)
				t.Add(m.ID, m.Modality, amount, unit, name)
			}
			if err := t.Render(a.Stdout, st, a.tableWidth(), ""); err != nil {
				return err
			}
			if a.Term.StdoutTTY && !a.opts.quiet {
				fmt.Fprintln(a.Stdout, st.Dim(fmt.Sprintf("\n%d models · prices in USD%s · details: %s models get <model>", len(models), priceNote(client), brand.Binary)))
			}
			return nil
		},
	}
	c.Flags().StringVar(&modality, "modality", "", "filter: video, image, audio, 3d, text or embedding")
	c.Flags().StringVar(&taskType, "task-type", "", "filter by task type, e.g. image-to-video")
	_ = c.RegisterFlagCompletionFunc("modality", cobra.FixedCompletions([]string{"video", "image", "audio", "3d", "text", "embedding"}, cobra.ShellCompDirectiveNoFileComp))
	return c
}

func priceNote(c *api.Client) string {
	if c.HasKey() {
		return " for your account"
	}
	return " (public list)"
}

// fromPrice is the catalogue's "from" price, rounded up to $0.0001 like every user-facing amount,
// split into the amount and its (dim) unit so amounts align in tables.
func fromPrice(st ui.Style, p api.Pricing) (amount, unit string) {
	if p.Type == "quote" || p.StartingPrice == nil {
		return st.Dim("quote"), ""
	}
	n, err := ui.ParseNano(p.StartingPrice.Price)
	if err != nil {
		return "—", ""
	}
	return n.USD(), st.Dim(ui.ShortUnit(p.StartingPrice.Meter, p.StartingPrice.Per))
}

func fromPriceText(p api.Pricing) string {
	amount, unit := fromPrice(ui.Style{}, p)
	return amount + unit
}

func newModelsGetCmd(a *App) *cobra.Command {
	c := &cobra.Command{
		Use:               "get <model>",
		Aliases:           []string{"show"},
		Short:             "Show a model's parameters, prices and an example",
		Example:           "\nvber models list                       # every model ID\nvber models get <model-id>\nvber models get <model-id> --json",
		Args:              exactArgs(1, "one model ID"),
		ValidArgsFunction: a.completeModels(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := a.client(true)
			if err != nil {
				return err
			}
			m, res, err := client.GetModel(cmd.Context(), args[0], a.locale())
			if err != nil {
				return err
			}
			if a.jsonOut() {
				return a.printJSON(res.Body)
			}
			return a.renderModel(m)
		},
	}
	return c
}

func (a *App) renderModel(m *api.ModelDetail) error {
	st := a.out()
	w := a.Stdout
	width := a.Term.Width()
	if width <= 0 || width > 100 {
		width = 100
	}
	fmt.Fprintf(w, "\n  %s  %s  %s\n", st.Bold(a.text(m.DisplayName)), st.Dim(m.ID), st.Status(m.Status))
	if d := strings.TrimSpace(a.text(m.Description)); d != "" {
		for _, l := range ui.Wrap(d, width-4) {
			fmt.Fprintln(w, "  "+st.Dim(l))
		}
	}
	fmt.Fprintln(w)
	var kv ui.KV
	kv.Add("Type", m.Modality+st.Dim("  "+ui.GlyphDot+"  "+m.Mode+"  "+ui.GlyphDot+"  "+m.Endpoint))
	kv.Add("Tasks", strings.Join(m.TaskTypes, ", "))
	if m.Modality == "text" {
		kv.Add("Reads", strings.Join(append([]string{"text"}, m.ChatInputs...), ", "))
	}
	kv.Add("Developer", a.text(m.Vendor))
	kv.Add("Tags", strings.Join(m.Tags, ", "))
	if m.RetiresAt > 0 {
		kv.Add("Retires", retiresAt(m.RetiresAt, true))
	}
	if m.Status == "preview" {
		kv.Add("Preview", "not on sale yet; parameters and prices may change")
	}
	kv.Add("Replacement", a.text(m.Replacement))
	if err := kv.Render(w, st, "  "); err != nil {
		return err
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "  "+st.Bold("Pricing"))
	if m.Pricing.Type == "quote" {
		fmt.Fprintln(w, "  "+st.Dim("Charged on actual consumption; get a conservative estimate with: ")+brand.Binary+" quote "+m.ID+" --input …")
	}
	if len(m.Pricing.Items) > 0 {
		t := ui.Table{Columns: []ui.Column{{Title: "Price", Align: ui.Right}, {Title: "Per"}, {Title: "When", Flex: true, Min: 10}}}
		// Unit prices are exact (4 to 9 decimals) and never rounded per line: only a charge is
		// rounded, once. The column lines up on the decimal point.
		prices := make([]string, len(m.Pricing.Items))
		for i, it := range m.Pricing.Items {
			prices[i] = ui.Sanitize(it.Price)
			if n, err := ui.ParseNano(it.Price); err == nil {
				prices[i] = n.ExactUSD()
			}
		}
		aligned := ui.AlignDecimals(prices)
		for i, it := range m.Pricing.Items {
			unit := ui.StartedUnit(ui.MeterUnit(it.Meter, it.Per), it.Per, it.Increment)
			if it.Label != "" {
				unit += st.Dim(" (" + labelText(it.Label) + ")")
			}
			t.Add(st.Accent(prices[i])+aligned[i][len(prices[i]):], unit, conditionText(it.Conditions))
		}
		if err := t.Render(w, st, a.tableWidth(), "  "); err != nil {
			return err
		}
		fmt.Fprintln(w, "  "+st.Dim("A request's charge sums these lines and is rounded up once to $0.0001."))
	}
	if m.Pricing.MinCharge != "" {
		fmt.Fprintln(w, "  "+st.Dim("Minimum charge per request: ")+ui.Money(m.Pricing.MinCharge))
	}

	params := schema.Params(m.InputSchema)
	if len(params) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  "+st.Bold("Parameters"))
		if err := a.paramTable(params, m).Render(w, st, a.tableWidth(), "  "); err != nil {
			return err
		}
		a.paramTexts(w, st, params, width)
	}
	if ex := exampleCommand(m); ex != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  "+st.Bold("Try it"))
		fmt.Fprintln(w, "  "+st.Dim("$")+" "+ex)
	}
	fmt.Fprintln(w)
	return nil
}

// retiresAt formats a model's end time in UTC: the date, or the date and time.
func retiresAt(unix int64, withTime bool) string {
	t := time.Unix(unix, 0).UTC()
	if withTime {
		return t.Format("2006-01-02 15:04 UTC")
	}
	return t.Format("2006-01-02")
}

// warnRetiring prints one stderr line before a model with an end time is run or priced. The detail
// was fetched for the command anyway; --json and --quiet stay silent.
func (a *App) warnRetiring(m *api.ModelDetail) {
	if m.RetiresAt <= 0 || a.opts.quiet || a.jsonOut() {
		return
	}
	msg := ui.Sanitize(m.ID) + " retires on " + retiresAt(m.RetiresAt, true)
	if m.Replacement != "" {
		msg += "; move to " + ui.Sanitize(m.Replacement)
	}
	a.warn("%s", msg)
}

func (a *App) paramTable(params []schema.Param, m *api.ModelDetail) *ui.Table {
	st := a.out()
	t := ui.Table{Columns: []ui.Column{{Title: "Flag"}, {Title: "Type"}, {Title: "Default"}, {Title: "Allowed", Flex: true, Min: 12}}}
	for _, p := range params {
		flag := "--" + p.Flag
		if p.Required {
			flag += st.Accent(" *")
		}
		def := ""
		if p.HasDefault {
			def = schema.Format(p.Default)
			if def == "[]" {
				def = ""
			}
		}
		allowed := p.Range()
		if p.Upload != "" {
			allowed = strings.TrimSpace(p.Upload + " file or URL " + allowed)
		}
		if p.IsList() && p.MaxItems > 0 {
			allowed = strings.TrimSpace(allowed + fmt.Sprintf(" (repeat, up to %d)", p.MaxItems))
		}
		if p.Kind == schema.Boolean {
			allowed = "true, false"
		}
		t.Add(flag, st.Dim(p.TypeName()), def, allowed)
	}
	_ = m
	return &t
}

// paramTexts says what each parameter does, in the words of the model's schema: the flag, then its
// text wrapped beside it. A text is never cut: half a rule is worse than none.
func (a *App) paramTexts(w io.Writer, st ui.Style, params []schema.Param, width int) {
	flags := 0
	for _, p := range params {
		if p.Description != "" {
			flags = max(flags, len(p.Flag)+2)
		}
	}
	if flags == 0 {
		return
	}
	fmt.Fprintln(w)
	for _, p := range params {
		text := strings.TrimSpace(a.text(p.Description))
		if text == "" {
			continue
		}
		for i, l := range ui.Wrap(text, max(width-flags-6, 24)) {
			flag := ""
			if i == 0 {
				flag = "--" + p.Flag
			}
			fmt.Fprintf(w, "  %-*s  %s\n", flags, flag, st.Dim(l))
		}
	}
}

func labelText(label string) string {
	if label == "input_image" {
		return "per input image"
	}
	return strings.ReplaceAll(label, "_", " ")
}

func conditionText(c map[string]any) string {
	if len(c) == 0 {
		return ""
	}
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		v := schema.Format(c[k])
		v = strings.ReplaceAll(v, "|", " or ")
		parts[i] = k + " " + v
	}
	return strings.Join(parts, ", ")
}

// kindOf is the run subcommand that fits a model.
func kindOf(m *api.Model) string {
	for _, t := range m.TaskTypes {
		if strings.HasSuffix(t, "upscale") {
			return "upscale"
		}
	}
	switch m.Modality {
	case "text":
		return "chat"
	case "image", "video", "audio", "3d":
		return m.Modality
	case "embedding":
		return "embed"
	}
	return ""
}

// exampleCommand turns the model's first documented example into a runnable command line.
func exampleCommand(m *api.ModelDetail) string {
	kind := kindOf(&m.Model)
	if kind == "" || kind == "chat" {
		if kind == "chat" {
			return brand.Binary + " run chat " + m.ID + " " + shellQuote("Hello!")
		}
		return ""
	}
	if kind == "embed" {
		return brand.Binary + " run embed " + m.ID + " " + shellQuote("red fox") + " " + shellQuote("arctic fox") + " -o vectors.json"
	}
	if len(m.Examples) == 0 {
		return brand.Binary + " run " + kind + " " + m.ID + " --help"
	}
	in := m.Examples[0].Input
	parts := []string{brand.Binary, "run", kind, m.ID}
	if p, ok := in["prompt"].(string); ok {
		parts = append(parts, shellQuote(p))
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		if k != "prompt" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch v := in[k].(type) {
		case []any:
			for _, x := range v {
				parts = append(parts, "--"+schema.FlagName(k), shellQuote(schema.Format(x)))
			}
		case map[string]any:
			parts = append(parts, "-p", shellQuote(k+"="+schema.Format(v)))
		default:
			parts = append(parts, "--"+schema.FlagName(k), shellQuote(schema.Format(v)))
		}
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("-_./:=,@%+", r)
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// completeModels completes model IDs (optionally of one run kind).
func (a *App) completeModels(kind string) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		return a.modelCompletions(cmd.Context(), kind), cobra.ShellCompDirectiveNoFileComp
	}
}

func (a *App) modelCompletions(ctx context.Context, kind string) []cobra.Completion {
	if a.setup() != nil {
		return nil
	}
	client, err := a.client(true)
	if err != nil {
		return nil
	}
	list, _, err := client.ListModels(ctx, api.ListModelsParams{Locale: a.locale()})
	if err != nil {
		return nil
	}
	var out []cobra.Completion
	for i := range list.Data {
		m := &list.Data[i]
		if kind != "" && kindOf(m) != kind && kind != m.Modality {
			continue
		}
		out = append(out, cobra.CompletionWithDesc(m.ID, ui.OneLine(ui.Sanitize(m.DisplayName))))
	}
	return out
}
