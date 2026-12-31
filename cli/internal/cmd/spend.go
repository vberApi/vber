package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/pflag"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/config"
	"go.vber.ai/cli/internal/ui"
)

// spendOpts are the spending controls of every command that runs a model.
type spendOpts struct {
	maxCostEstimate string // --max-cost-estimate as typed ("" when not given)
	yes             bool   // --yes: run without the confirmation prompt
}

func (s *spendOpts) flags(fs *pflag.FlagSet, confirm bool) {
	fs.StringVar(&s.maxCostEstimate, "max-cost-estimate", "", "refuse the request when its cost estimate is above this many `usd`, e.g. 0.50 (a limit on the estimate: the charge follows actual usage; none: no limit)")
	if confirm {
		fs.BoolVarP(&s.yes, "yes", "y", false, "run without asking, whatever the estimate")
	}
}

// estimateLimit is the max_cost_estimate a request is sent with and where it came from ("" when none).
// It limits the estimate, not the charge: the API refuses a request whose estimate is above it, and
// the charge follows actual usage.
type estimateLimit struct {
	usd    string // 4 decimals, e.g. "0.5000"
	source string // "--max-cost-estimate", "VBER_MAX_COST_ESTIMATE", "profile" or limitConfirmed
}

// limitConfirmed is the source of a limit set by answering yes to "Estimate $X": the confirmed estimate.
const limitConfirmed = "confirmed"

// resolveLimit picks the request's max_cost_estimate: --max-cost-estimate, else VBER_MAX_COST_ESTIMATE, else the profile's
// max_cost_estimate. "none" (flag or variable) removes a limit set further down for this command.
func (a *App) resolveLimit(flag string) (estimateLimit, error) {
	// surface:former-name — the variable's former name is said out loud, never dropped, or a limit
	// someone relies on would stop refusing requests without a word.
	if strings.TrimSpace(a.env("MAX_COST")) != "" {
		return estimateLimit{}, usageErr(brand.EnvPrefix + "MAX_COST was renamed " + brand.EnvPrefix +
			"MAX_COST_ESTIMATE: it limits the cost estimate, not the charge, which follows actual usage")
	}
	sources := []struct{ value, name string }{
		{flag, "--max-cost-estimate"},
		{a.env("MAX_COST_ESTIMATE"), brand.EnvPrefix + "MAX_COST_ESTIMATE"},
		{a.profile().MaxCostEstimate, "profile"},
	}
	for _, s := range sources {
		v := strings.TrimSpace(s.value)
		if v == "" {
			continue
		}
		if strings.EqualFold(v, "none") {
			a.limit = estimateLimit{}
			return a.limit, nil
		}
		usd, n, err := ui.ParseLimit(v)
		if err != nil {
			return estimateLimit{}, usageErr(s.name + ": " + err.Error())
		}
		if n <= 0 {
			return estimateLimit{}, usageErr(s.name + " must be above 0 (none removes the limit)")
		}
		a.limit = estimateLimit{usd: usd, source: s.name}
		return a.limit, nil
	}
	a.limit = estimateLimit{}
	return a.limit, nil
}

// limitHint says how to raise the limit that refused a request (max_cost_estimate_exceeded).
func (a *App) limitHint() string {
	bin := brand.Binary
	smaller := "or make the request smaller (fewer output tokens, a shorter or lower-resolution video …)"
	switch a.limit.source {
	case limitConfirmed:
		// The estimate rose between the confirmation and the run (the price changed, or the media
		// were measured): nothing ran; a new run shows the new estimate before asking again.
		return "the estimate is now above the " + ui.Money(a.limit.usd) + " you confirmed; run it again to see the new price"
	case brand.EnvPrefix + "MAX_COST_ESTIMATE":
		return "raise " + brand.EnvPrefix + "MAX_COST_ESTIMATE (now " + a.limit.usd + ") " + smaller
	case "profile":
		return "raise the profile's limit (" + bin + " config set max_cost_estimate <usd>, now " + a.limit.usd + ") or pass --max-cost-estimate, " + smaller
	}
	return "raise --max-cost-estimate " + smaller
}

// canAsk reports whether a person can answer a prompt: standard input and error are terminals and
// the output is not JSON.
func (a *App) canAsk() bool {
	return a.Term.StdinTTY && a.Term.StderrTTY && !a.jsonOut()
}

// confirmAbove is the estimate from which an interactive run asks first (profile confirm_above).
func (a *App) confirmAbove() ui.Nano {
	v := a.profile().ConfirmAbove
	if v == "" {
		v = config.DefaultConfirmAbove
	}
	if _, n, err := ui.ParseLimit(v); err == nil {
		return n
	}
	_, n, _ := ui.ParseLimit(config.DefaultConfirmAbove)
	return n
}

// spendCheck is what confirmSpend learnt before a run.
type spendCheck struct {
	note string // for the status line: "estimate $0.0360"
	// confirmed is the estimate the person agreed to (4 decimals): the run is sent with it as
	// max_cost_estimate, so the request is refused if its estimate has risen above what they agreed
	// to. It does not limit the charge, which follows actual usage. "" when nothing was confirmed.
	confirmed string
}

// limit is the max_cost_estimate the run goes out with: the confirmed estimate, else the resolved one.
func (c spendCheck) limit(resolved estimateLimit) estimateLimit {
	if c.confirmed == "" {
		return resolved
	}
	return estimateLimit{usd: c.confirmed, source: limitConfirmed}
}

// confirmSpend prices a run before it starts when a person is at the terminal. An estimate at or
// above confirm_above is shown as "Estimate $X" and must be confirmed; after a yes the run is sent
// with max_cost_estimate = X (at or below a limit already set, since a higher estimate was refused),
// so it is refused if its estimate has risen above what the person agreed to. The charge still
// follows actual usage and can differ from the estimate. A smaller estimate is not asked about and
// comes back as a note for the status line ("estimate $0.0360"). Scripts, pipes, --json and --yes
// skip the dry run: a max_cost_estimate they set still refuses a request whose estimate is above it.
// The dry run goes out under its own idempotency key, so the run that follows keeps the caller's.
func (a *App) confirmSpend(ctx context.Context, client *api.Client, model, path string, quoteBody any, yes bool) (spendCheck, error) {
	if yes || !a.canAsk() {
		return spendCheck{}, nil
	}
	live := a.live("Pricing " + model)
	res, err := client.Generate(ctx, path, quoteBody, "")
	live.Stop()
	if err != nil {
		return spendCheck{}, err
	}
	var q api.Quote
	if err := json.Unmarshal(res.Body, &q); err != nil || q.Object != "quote" {
		return spendCheck{}, errors.New("unexpected answer to the dry run")
	}
	confirmed, est, err := ui.ParseLimit(q.CostEstimate) // 4 decimals: the max_cost_estimate form
	if err != nil {
		return spendCheck{}, fmt.Errorf("unexpected estimate %q", q.CostEstimate)
	}
	if est < a.confirmAbove() {
		return spendCheck{note: "estimate " + ui.Money(q.CostEstimate)}, nil
	}
	st := a.errs()
	parts := []string{st.Dim("Estimate ") + st.AccentBold(ui.Money(q.CostEstimate)), st.Dim("charged on actual usage")}
	fmt.Fprintln(a.Stderr, "  "+strings.Join(parts, "  "+st.Dim(ui.GlyphDot)+"  "))
	ok, err := a.ask(ctx, "Run "+model+"?")
	if err != nil {
		return spendCheck{}, err
	}
	if !ok {
		return spendCheck{}, errDeclined
	}
	if est == 0 {
		confirmed = "" // a free request: max_cost_estimate must be above 0, and there is nothing to check
	}
	return spendCheck{note: "estimate " + ui.Money(q.CostEstimate), confirmed: confirmed}, nil
}

// withNote appends a dim note to a status line ("Generating with m · estimate $0.0360").
func (a *App) withNote(text, note string) string {
	if note == "" {
		return text
	}
	return text + " " + a.errs().Dim(ui.GlyphDot+" "+note)
}

// ask prints a yes/no question on stderr and reads the answer; Enter means yes. Ctrl-C while
// waiting interrupts the command, end of input (Ctrl-D) answers no.
func (a *App) ask(ctx context.Context, question string) (bool, error) {
	return a.askDefault(ctx, question, true, "nothing was run or charged")
}

// askDefault is ask with the answer Enter gives (def) and what an interrupt left undone: a question
// before something is destroyed defaults to no.
func (a *App) askDefault(ctx context.Context, question string, def bool, undone string) (bool, error) {
	choices := "[Y/n]"
	if !def {
		choices = "[y/N]"
	}
	fmt.Fprintf(a.Stderr, "  %s %s ", question, a.errs().Dim(choices))
	type answer struct {
		line string
		err  error
	}
	got := make(chan answer, 1)
	in := a.stdinReader()
	go func() {
		line, err := in.ReadString('\n')
		got <- answer{line, err}
	}()
	select {
	case <-ctx.Done():
		fmt.Fprintln(a.Stderr)
		return false, &interruptedError{hint: undone}
	case r := <-got:
		if r.err != nil && !errors.Is(r.err, io.EOF) {
			return false, r.err
		}
		ans := strings.ToLower(strings.TrimSpace(r.line))
		if r.err != nil && ans == "" {
			fmt.Fprintln(a.Stderr) // Ctrl-D: the prompt line has no newline of its own
			return false, nil
		}
		if ans == "" {
			return def, nil
		}
		return ans == "y" || ans == "yes", nil
	}
}

// stdinReader is the one buffered reader of standard input, shared by prompts and the chat REPL so
// that neither loses what the other buffered.
func (a *App) stdinReader() *bufio.Reader {
	if a.stdin == nil {
		a.stdin = bufio.NewReader(a.Stdin)
	}
	return a.stdin
}

// errDeclined: the person answered no at the confirmation prompt.
var errDeclined = &declinedError{}

type declinedError struct{ msg string }

func (e *declinedError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return "not run; nothing was charged"
}
