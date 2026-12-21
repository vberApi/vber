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
	maxCost string // --max-cost as typed ("" when not given)
	yes     bool   // --yes: run without the confirmation prompt
}

func (s *spendOpts) flags(fs *pflag.FlagSet, confirm bool) {
	fs.StringVar(&s.maxCost, "max-cost", "", "never charge more than this many `usd`, e.g. 0.50 (refused before running when the estimate is higher; none: no cap)")
	if confirm {
		fs.BoolVarP(&s.yes, "yes", "y", false, "run without asking, whatever the estimate")
	}
}

// spendCap is the max_cost a request is sent with and where it came from ("" when uncapped).
type spendCap struct {
	usd    string // 4 decimals, e.g. "0.5000"
	source string // "--max-cost", "VBER_MAX_COST", "profile" or capConfirmed
}

// capConfirmed is the source of a cap set by answering yes to "Up to $X": the confirmed estimate.
const capConfirmed = "confirmed"

// resolveCap picks the request's max_cost: --max-cost, else VBER_MAX_COST, else the profile's
// max_cost. "none" (flag or variable) removes a cap set further down for this command.
func (a *App) resolveCap(flag string) (spendCap, error) {
	sources := []struct{ value, name string }{
		{flag, "--max-cost"},
		{a.env("MAX_COST"), brand.EnvPrefix + "MAX_COST"},
		{a.profile().MaxCost, "profile"},
	}
	for _, s := range sources {
		v := strings.TrimSpace(s.value)
		if v == "" {
			continue
		}
		if strings.EqualFold(v, "none") {
			a.cap = spendCap{}
			return a.cap, nil
		}
		usd, n, err := ui.ParseLimit(v)
		if err != nil {
			return spendCap{}, usageErr(s.name + ": " + err.Error())
		}
		if n <= 0 {
			return spendCap{}, usageErr(s.name + " must be above 0 (none removes the cap)")
		}
		a.cap = spendCap{usd: usd, source: s.name}
		return a.cap, nil
	}
	a.cap = spendCap{}
	return a.cap, nil
}

// capHint says how to raise the cap that refused a request (max_cost_exceeded).
func (a *App) capHint() string {
	bin := brand.Binary
	smaller := "or make the request smaller (fewer output tokens, a shorter or lower-resolution video …)"
	switch a.cap.source {
	case capConfirmed:
		// The estimate rose between the confirmation and the run (the price changed, or the media
		// were measured): nothing ran; a new run shows the new estimate before asking again.
		return "the estimate is now above the " + ui.Money(a.cap.usd) + " you confirmed; run it again to see the new price"
	case brand.EnvPrefix + "MAX_COST":
		return "raise " + brand.EnvPrefix + "MAX_COST (now " + a.cap.usd + ") " + smaller
	case "profile":
		return "raise the profile's cap (" + bin + " config set max_cost <usd>, now " + a.cap.usd + ") or pass --max-cost, " + smaller
	}
	return "raise --max-cost " + smaller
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
	note string // for the status line: "estimate $0.0360", or "up to $1.3955" once confirmed
	// bound is the confirmed estimate (4 decimals): the run is sent with it as max_cost, so the
	// amount the person agreed to is the most it can be charged. "" when nothing was confirmed.
	bound string
}

// cap is the max_cost the run goes out with: the confirmed amount, else the resolved cap.
func (c spendCheck) cap(resolved spendCap) spendCap {
	if c.bound == "" {
		return resolved
	}
	return spendCap{usd: c.bound, source: capConfirmed}
}

// confirmSpend prices a run before it starts when a person is at the terminal. An estimate at or
// above confirm_above is shown as "Up to $X" and must be confirmed; a yes binds it: the run is sent
// with max_cost = X (never above a cap already set, since a higher estimate was refused), because
// the charge follows actual usage and could otherwise exceed the amount agreed to. A smaller
// estimate is not asked about and comes back as a note for the status line ("estimate $0.0360").
// Scripts, pipes, --json and --yes skip the dry run: max_cost still bounds what they can be charged.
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
	bound, est, err := ui.ParseLimit(q.CostEstimate) // 4 decimals: the max_cost form
	if err != nil {
		return spendCheck{}, fmt.Errorf("unexpected estimate %q", q.CostEstimate)
	}
	if est < a.confirmAbove() {
		return spendCheck{note: "estimate " + ui.Money(q.CostEstimate)}, nil
	}
	st := a.errs()
	parts := []string{st.Dim("Up to ") + st.AccentBold(ui.Money(q.CostEstimate)), st.Dim("charged on actual usage")}
	fmt.Fprintln(a.Stderr, "  "+strings.Join(parts, "  "+st.Dim(ui.GlyphDot)+"  "))
	ok, err := a.ask(ctx, "Run "+model+"?")
	if err != nil {
		return spendCheck{}, err
	}
	if !ok {
		return spendCheck{}, errDeclined
	}
	if est == 0 {
		bound = "" // a free request: max_cost must be above 0, and there is nothing to bound
	}
	return spendCheck{note: "up to " + ui.Money(q.CostEstimate), bound: bound}, nil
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
