package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/schema"
	"go.vber.ai/cli/internal/ui"
)

func newRunCmd(a *App) *cobra.Command {
	c := &cobra.Command{
		Use:   "run",
		Short: "Run a model: chat, image, video, audio, 3d, upscale, embed",
		Long: `Run a model. Media commands take their flags from the model's own parameter schema, so
'vber run video <model> --help' lists exactly what that model accepts. Local files given to media
parameters are uploaded automatically. A URL of your own is read when the request runs, so keep it
publicly reachable until it has finished; a file that cannot be read fails with
input_unprocessable. A result with several files is saved whole with -o.`,
	}
	c.AddCommand(
		newRunChatCmd(a),
		newRunMediaCmd(a, "image", "Generate images"),
		newRunMediaCmd(a, "video", "Generate videos (waits for the task by default)"),
		newRunMediaCmd(a, "audio", "Synthesise speech, transcribe or generate audio"),
		newRunMediaCmd(a, "3d", "Generate 3D models (waits for the task by default)"),
		newRunMediaCmd(a, "upscale", "Upscale an image or a video"),
		newRunMediaCmd(a, "embed", "Embed text as vectors"),
	)
	return c
}

// runOpts are the options every media run accepts besides the model's own parameters.
type runOpts struct {
	input      string
	params     []string
	output     string
	noWait     bool
	timeout    time.Duration
	dryRun     bool
	webhookURL string
	metadata   []string
	idemKey    string
	force      bool
	help       bool
	spend      spendOpts
	limit      estimateLimit // resolved max_cost_estimate (the confirmed estimate after a yes at the prompt)
	estimate   string        // "estimate $X" from the confirmation dry run, for the status line
}

func (o *runOpts) flags(fs *pflag.FlagSet) {
	fs.StringVarP(&o.input, "input", "i", "", "model input: inline `json|@file|-` (flags override it); for a speech model also the text to speak")
	fs.StringArrayVarP(&o.params, "param", "p", nil, "set any input field: `key=value` (repeatable; JSON values allowed)")
	fs.StringVarP(&o.output, "output", "o", "", "save results to this `path` (a file or a directory)")
	fs.BoolVar(&o.noWait, "no-wait", false, "return the queued task immediately")
	fs.DurationVar(&o.timeout, "timeout", 30*time.Minute, "how long to wait for a task")
	fs.Lookup("timeout").DefValue = "30m"
	fs.BoolVar(&o.dryRun, "dry-run", false, "price the request without running it")
	fs.StringVar(&o.webhookURL, "webhook-url", "", "HTTPS `url` that receives this task's events")
	fs.StringArrayVar(&o.metadata, "metadata", nil, "`key=value` returned with the task (repeatable)")
	fs.StringVar(&o.idemKey, "idempotency-key", "", "retry-safety `key` for this exact request (default: random)")
	o.spend.flags(fs, true)
	fs.BoolVar(&o.force, "force", false, "overwrite existing output files")
	fs.BoolVarP(&o.help, "help", "h", false, "show the model's parameters")
}

func newRunMediaCmd(a *App, kind, short string) *cobra.Command {
	c := &cobra.Command{
		Use:                kind + " <model> [prompt] [flags]",
		Short:              short,
		DisableFlagParsing: true,
		Args:               cobra.ArbitraryArgs,
		ValidArgsFunction:  a.completeRun(kind),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runMedia(cmd, kind, args)
		},
	}
	return c
}

// paramValue is a pflag.Value backed by a schema parameter.
type paramValue struct {
	p    schema.Param
	vals []any
}

func (v *paramValue) String() string {
	if len(v.vals) == 0 {
		return ""
	}
	return schema.Format(v.vals[len(v.vals)-1])
}

func (v *paramValue) Set(s string) error {
	x, err := v.p.Parse(s)
	if err != nil {
		return err
	}
	if v.p.IsList() {
		if v.p.MaxItems > 0 && len(v.vals) >= v.p.MaxItems {
			return fmt.Errorf("--%s accepts at most %d values", v.p.Flag, v.p.MaxItems)
		}
		v.vals = append(v.vals, x)
	} else {
		v.vals = []any{x}
	}
	return nil
}

func (v *paramValue) Type() string { return v.p.TypeName() }

func (v *paramValue) value() any {
	if v.p.IsList() {
		return v.vals
	}
	return v.vals[0]
}

func normalizeFlag(_ *pflag.FlagSet, name string) pflag.NormalizedName {
	return pflag.NormalizedName(strings.ReplaceAll(name, "_", "-"))
}

// staticRunFlags is the flag set known before the model is fetched.
func staticRunFlags(cmd *cobra.Command, o *runOpts) *pflag.FlagSet {
	fs := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.SetNormalizeFunc(normalizeFlag)
	fs.SortFlags = false
	o.flags(fs)
	fs.AddFlagSet(cmd.InheritedFlags())
	return fs
}

// splitModel finds the model ID: the first positional argument, which must come before any
// model-specific flag (those are unknown until the model is fetched).
func splitModel(fs *pflag.FlagSet, args []string) (model string, rest []string, help bool, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			if model == "" && i+1 < len(args) {
				model = args[i+1]
				i++
			}
			// The marker stays: what follows it is text, for the parser of the model's flags too.
			rest = append(append(rest, "--"), args[i+1:]...)
			return model, rest, help, nil
		case arg == "-h" || arg == "--help":
			help = true
		case strings.HasPrefix(arg, "-") && arg != "-":
			name := strings.TrimLeft(arg, "-")
			name, _, hasValue := strings.Cut(name, "=")
			var f *pflag.Flag
			if strings.HasPrefix(arg, "--") {
				f = fs.Lookup(strings.ReplaceAll(name, "_", "-"))
			} else if len(name) == 1 {
				f = fs.ShorthandLookup(name)
			}
			if f == nil && model == "" {
				return "", nil, help, usageHint(fmt.Sprintf("unknown flag %s before the model", arg), "put the model first: "+brand.Binary+" run <kind> <model> [flags]")
			}
			rest = append(rest, arg)
			if f != nil && !hasValue && f.NoOptDefVal == "" && i+1 < len(args) {
				rest = append(rest, args[i+1])
				i++
			}
		default:
			if model == "" {
				model = arg
			} else {
				rest = append(rest, arg)
			}
		}
	}
	return model, rest, help, nil
}

// joinSwitches gives a switch the value written after it: "--watermark false" is "--watermark=false".
// A switch needs no value, so the flag parser would turn it on and read "false" as a word of the
// prompt: the opposite of what was asked, and charged.
func joinSwitches(fs *pflag.FlagSet, args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(out, args[i:]...)
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") || strings.Contains(arg, "=") || i+1 == len(args) {
			out = append(out, arg)
			continue
		}
		var f *pflag.Flag
		if name, long := strings.CutPrefix(arg, "--"); long {
			f = fs.Lookup(name)
		} else if len(arg) == 2 {
			f = fs.ShorthandLookup(arg[1:])
		}
		next := args[i+1]
		switch {
		case f == nil:
			out = append(out, arg)
		case f.NoOptDefVal == "": // takes a value, whatever it looks like
			out = append(out, arg, next)
			i++
		case f.NoOptDefVal == "true" && (next == "true" || next == "false"):
			out = append(out, arg+"="+next)
			i++
		default:
			out = append(out, arg)
		}
	}
	return out
}

func (a *App) runMedia(cmd *cobra.Command, kind string, args []string) error {
	ctx := cmd.Context()
	var o runOpts
	fs := staticRunFlags(cmd, &o)
	model, rest, help, err := splitModel(fs, args)
	if err != nil {
		return err
	}
	// Global flags (--profile, --json …) may sit anywhere; parse what is known so far.
	if err := a.parseKnown(cmd.InheritedFlags(), rest); err != nil {
		return err
	}
	if model == "" {
		if help {
			return a.kindHelp(ctx, cmd, kind, fs)
		}
		return usageHint("which model?", "list them: "+brand.Binary+" run "+kind+" --help")
	}
	client, err := a.client(help) // help works without a key
	if err != nil {
		return err
	}
	m, _, err := client.GetModel(ctx, model, a.locale())
	if err != nil {
		return err
	}
	if k := kindOf(&m.Model); k != kind && (kind != m.Modality || k != "upscale") {
		if k == "" {
			return usageErrf("%s cannot be run from the CLI (endpoint %s)", m.ID, m.Endpoint)
		}
		return usageHint(fmt.Sprintf("%s is not a%s %s model", m.ID, article(kind), kind), "run it with: "+brand.Binary+" run "+k+" "+m.ID)
	}

	params := schema.Params(m.InputSchema)
	values := map[string]*paramValue{}
	for _, p := range params {
		if fs.Lookup(p.Flag) != nil {
			continue // shadowed by a CLI option; reachable through -p name=value
		}
		v := &paramValue{p: p}
		f := fs.VarPF(v, p.Flag, "", p.Description)
		if p.Kind == schema.Boolean {
			f.NoOptDefVal = "true"
		}
		values[p.Name] = v
	}
	var dimensions int
	if kind == "embed" && fs.Lookup("dimensions") == nil {
		fs.IntVar(&dimensions, "dimensions", 0, "length of each vector, for a model that can shorten them")
	}
	if err := fs.Parse(joinSwitches(fs, rest)); err != nil {
		return usageHint(cleanFlagError(err), "see: "+brand.Binary+" run "+kind+" "+m.ID+" --help")
	}
	a.applyOpts()
	if help || o.help {
		return a.modelRunHelp(m, kind, params, fs)
	}
	a.warnRetiring(m)

	input, inputFromStdin, err := a.modelInput(params, o.input)
	if err != nil {
		return err
	}
	if err := parseParams(input, o.params); err != nil {
		return err
	}
	for name, v := range values {
		if len(v.vals) > 0 {
			input[name] = v.value()
		}
	}
	if kind == "embed" {
		if dimensions > 0 {
			input["dimensions"] = dimensions
		}
		if err := a.embedInput(input, fs.Args(), inputFromStdin); err != nil {
			return err
		}
	} else if err := a.applyPrompt(params, input, fs.Args(), inputFromStdin); err != nil {
		return err
	}
	if miss := missingRequired(params, input); len(miss) > 0 {
		return usageHint("missing "+strings.Join(miss, ", "), "see: "+brand.Binary+" run "+kind+" "+m.ID+" --help")
	}
	metadata, err := parseMetadata(o.metadata)
	if err != nil {
		return err
	}
	if !client.HasKey() {
		return &notLoggedInError{profile: a.profileName()}
	}

	if o.limit, err = a.resolveLimit(o.spend.maxCostEstimate); err != nil {
		return err
	}
	if !o.dryRun {
		// Before anything is paid for: an -o that cannot take the result is refused now, not after
		// the model ran and was charged.
		if err := checkOutput(o.output, o.force); err != nil {
			return err
		}
		// The key is chosen here so that every failure after the request was sent can name it:
		// rerunning under it returns the first result (the first task) instead of paying again.
		if o.idemKey == "" {
			o.idemKey = api.NewIdempotencyKey()
		}
	}
	multipart := m.Endpoint == "/v1/audio/transcriptions"
	files, err := findLocalFiles(params, input)
	if err != nil {
		return err
	}
	if !multipart {
		if err := a.uploadLocalFiles(ctx, client, files, input); err != nil {
			return err
		}
		// A transcription is priced from the audio itself, so it is not dry-run first (that would
		// upload the file twice); a max_cost_estimate still refuses it when its estimate is above the limit.
		if !o.dryRun {
			quote := requestBody(m, input, o.webhookURL, metadata, o.limit.usd, true)
			chk, err := a.confirmSpend(ctx, client, m.ID, m.Endpoint, quote, o.spend.yes)
			if err != nil {
				return err
			}
			o.estimate, o.limit = chk.note, chk.limit(o.limit)
			a.limit = o.limit
		}
	}

	switch m.Endpoint {
	case "/v1/tasks":
		return a.runTask(ctx, client, m, input, metadata, &o)
	case "/v1/images/generations", "/v1/images/edits":
		return a.runSyncImage(ctx, client, m, input, &o)
	case "/v1/audio/speech":
		return a.runSpeech(ctx, client, m, input, &o)
	case "/v1/audio/transcriptions":
		return a.runTranscription(ctx, client, m, input, files, &o)
	case "/v1/embeddings":
		return a.runEmbed(ctx, client, m, input, &o)
	}
	return a.runGeneric(ctx, client, m, input, &o)
}

// cleanFlagError drops pflag's 'invalid argument "x" for "--f" flag:' preamble when the value's own
// message already names the flag.
func cleanFlagError(err error) string {
	msg := err.Error()
	if i := strings.LastIndex(msg, " flag: "); strings.HasPrefix(msg, "invalid argument") && i >= 0 && strings.HasPrefix(msg[i+7:], "--") {
		return msg[i+7:]
	}
	return msg
}

func article(kind string) string {
	if strings.ContainsAny(kind[:1], "aeiou") {
		return "n"
	}
	return ""
}

// parseKnown parses only the global flags so --json/--profile/--base-url apply before the model is
// fetched; everything else is parsed once, in the second pass.
func (a *App) parseKnown(global *pflag.FlagSet, rest []string) error {
	probe := pflag.NewFlagSet("probe", pflag.ContinueOnError)
	probe.SetOutput(io.Discard)
	probe.SetNormalizeFunc(normalizeFlag)
	probe.ParseErrorsAllowlist.UnknownFlags = true
	global.VisitAll(func(f *pflag.Flag) {
		if f.Name != "help" {
			probe.AddFlag(f)
		}
	})
	_ = probe.Parse(rest)
	a.applyOpts()
	return a.setupProfile()
}

// modelInput reads --input: the whole model input as a JSON object, @file or - (standard input).
// A speech model has a text parameter that is itself called "input", and its documented call is
// `--input 'some text' --voice …`: for such a model a value that is none of those three forms is
// that text. A JSON object, @file and - keep their meaning for every model.
func (a *App) modelInput(params []schema.Param, spec string) (input map[string]any, fromStdin bool, err error) {
	if spec != "" && spec != "-" && !strings.HasPrefix(spec, "@") && !strings.HasPrefix(strings.TrimSpace(spec), "{") {
		for _, p := range params {
			if p.Name == "input" && p.Kind == schema.String {
				return map[string]any{"input": spec}, false, nil
			}
		}
	}
	input, err = a.readInput(spec)
	return input, spec == "-", err
}

// applyPrompt maps positional words to the prompt (or the text input of speech models) and reads
// standard input for "-" or a required prompt that was not given.
func (a *App) applyPrompt(params []schema.Param, input map[string]any, words []string, stdinUsed bool) error {
	var target *schema.Param
	for _, name := range []string{"prompt", "input", "text"} {
		for i := range params {
			if params[i].Name == name && params[i].Kind == schema.String {
				target = &params[i]
				break
			}
		}
		if target != nil {
			break
		}
	}
	if target == nil {
		if len(words) > 0 {
			return usageErrf("unexpected argument %q (this model has no prompt)", strings.Join(words, " "))
		}
		return nil
	}
	text := strings.Join(words, " ")
	_, given := input[target.Name]
	switch {
	case text == "-":
		if stdinUsed {
			return usageErr("standard input is already used by --input -")
		}
		b, err := io.ReadAll(io.LimitReader(a.Stdin, 1<<20))
		if err != nil {
			return err
		}
		text = strings.TrimSpace(string(b))
	case text == "" && !given && target.Required && !a.Term.StdinTTY && !stdinUsed && a.Stdin != nil:
		b, err := io.ReadAll(io.LimitReader(a.Stdin, 1<<20))
		if err != nil {
			return err
		}
		text = strings.TrimSpace(string(b))
	}
	if text != "" {
		if given {
			return usageErrf("the prompt is given twice (argument and --%s)", target.Flag)
		}
		input[target.Name] = text
	}
	return nil
}

// ---- asynchronous tasks -------------------------------------------------------------------------

func (a *App) runTask(ctx context.Context, client *api.Client, m *api.ModelDetail, input map[string]any, metadata map[string]string, o *runOpts) error {
	if o.dryRun {
		live := a.live("Pricing " + m.ID)
		res, err := client.Generate(ctx, m.Endpoint, requestBody(m, input, o.webhookURL, metadata, o.limit.usd, true), o.idemKey)
		live.Stop()
		if err != nil {
			return err
		}
		return a.renderQuote(m, res)
	}
	live := a.live(a.withNote("Submitting to "+m.ID, o.estimate))
	res, err := client.Generate(ctx, m.Endpoint, requestBody(m, input, o.webhookURL, metadata, o.limit.usd, false), o.idemKey)
	live.Stop()
	if err != nil {
		return err
	}
	var task api.Task
	if err := json.Unmarshal(res.Body, &task); err != nil {
		return unreadable(client, o.idemKey, err)
	}
	if o.noWait {
		if a.jsonOut() {
			return a.printJSON(res.Body)
		}
		a.renderTaskSubmitted(&task)
		return nil
	}
	final, raw, err := a.waitTask(ctx, client, &task, o.timeout)
	if err != nil {
		var ie *interruptedError
		if errors.As(err, &ie) {
			ie.idemKey = o.idemKey
		}
		var pe *taskPollError
		if errors.As(err, &pe) {
			pe.idemKey = o.idemKey
		}
		return err
	}
	return a.finishTask(ctx, client, final, raw, o.output, o.force, o.idemKey)
}

// finishTask downloads (with -o) and renders a terminal task; failure maps to its exit code. The
// task is always shown, also when saving its files failed: it ran and was charged, and its ID is
// what gets the files (tasks download).
func (a *App) finishTask(ctx context.Context, client *api.Client, t *api.Task, raw []byte, output string, force bool, idemKey string) error {
	var saved []savedFile
	var saveErr error
	if t.Status == "succeeded" && output != "" {
		saved, saveErr = a.saveOutputs(ctx, collectOutputs(t.Output), output, t.ID, force, a.taskRenewer(ctx, client, t.ID))
	}
	if a.jsonOut() {
		if err := a.printJSON(raw); err != nil {
			return err
		}
		if saveErr == nil {
			a.reportSaved(saved)
		}
	} else {
		a.renderTaskResult(t, saved, saveErr == nil)
	}
	if saveErr != nil {
		return &resultSaveError{err: saveErr, taskID: t.ID, idemKey: idemKey,
			hint: "get the files: " + brand.Binary + " tasks download " + t.ID + " -o " + shellQuote(output) + "   (nothing is charged again)"}
	}
	if t.Status != "succeeded" {
		return &taskEndedError{task: t}
	}
	return nil
}

// taskState is the live line's state of a task: "queued · position 3", "processing".
func (a *App) taskState(t *api.Task) string {
	if t.Status == "queued" && t.QueuePosition != nil {
		return fmt.Sprintf("queued %s position %d", a.errs().Dim(ui.GlyphDot), *t.QueuePosition)
	}
	return t.Status
}

const (
	// pollPatience is how long a wait goes on without one good answer before it reports the last
	// failure.
	pollPatience = 5 * time.Minute
	// maxPollDelay bounds the pause between polls, whatever Retry-After asks for.
	maxPollDelay = 30 * time.Second
)

// waitTask polls until the task is terminal, drawing a progress line. The task runs on the platform
// whatever happens here, so a poll that fails for a passing reason does not end the wait; it ends
// at timeout, on a lasting refusal, or after pollPatience without a good answer, and every such
// error names the task. t may hold only an ID (tasks wait): it is then read at once.
func (a *App) waitTask(ctx context.Context, client *api.Client, t *api.Task, timeout time.Duration) (*api.Task, []byte, error) {
	start := a.now()
	lastGood := start
	patience := a.pollPatience
	if patience <= 0 {
		patience = pollPatience
	}
	title := func() string {
		if t.Status == "" {
			return "Reading " + t.ID
		}
		return t.Model + " " + a.errs().Dim(ui.GlyphDot) + " " + a.taskState(t)
	}
	live := a.live(title())
	defer live.Stop()
	var raw []byte
	step := a.PollInterval
	if step <= 0 {
		step = time.Second
	}
	pace, delay := step, step
	if t.Status == "" {
		pace, delay = 0, 0
	}
	draw := func() {
		live.Set(title())
		frac := -1.0
		if t.Status == "processing" && t.Progress > 0 {
			frac = float64(t.Progress) / 100
		}
		suffix := ui.Clock(a.now().Sub(start))
		if frac >= 0 {
			suffix = fmt.Sprintf("%d%%  %s", t.Progress, suffix)
		}
		live.Progress(frac, suffix)
	}
	for !t.Terminal() {
		draw()
		if timeout > 0 {
			left := timeout - a.now().Sub(start)
			if left <= 0 {
				return nil, nil, &waitTimeoutError{id: t.ID, status: t.Status, position: t.QueuePosition}
			}
			delay = min(delay, left)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil, &interruptedError{taskID: t.ID, hint: keepsRunningHint(t)}
		case <-timer.C:
		}
		next, body, err := a.pollTask(ctx, client, t.ID, start, timeout)
		if err == nil {
			t, raw, lastGood = next, body, a.now()
			if pace < 4*step {
				pace += step
			}
			delay = pace
			continue
		}
		if ctx.Err() != nil {
			return nil, nil, &interruptedError{taskID: t.ID, hint: keepsRunningHint(t)}
		}
		if errors.Is(err, errWaitDeadline) {
			return nil, nil, &waitTimeoutError{id: t.ID, status: t.Status, position: t.QueuePosition}
		}
		wait, transient := transientPoll(err)
		if !transient || a.now().Sub(lastGood) >= patience {
			return nil, nil, &taskPollError{err: err, taskID: t.ID, follow: transient || t.Status != ""}
		}
		delay = min(max(2*delay, step, wait), maxPollDelay)
	}
	if raw == nil {
		b, err := json.Marshal(t)
		if err != nil {
			return nil, nil, err
		}
		raw = b
	}
	return t, raw, nil
}

// errWaitDeadline: the wait's --timeout ended the poll.
var errWaitDeadline = errors.New("the wait's timeout was reached")

// pollTask reads the task once. The read, with its own retries, ends with the wait's timeout (after
// a second at least, so that the last read has a chance): the error is then errWaitDeadline. Only
// the poll's own deadline says so: a network timeout (dial, DNS, an attempt that got no answer)
// also matches context.DeadlineExceeded, yet it is a passing failure that must not end the wait.
func (a *App) pollTask(ctx context.Context, client *api.Client, id string, start time.Time, timeout time.Duration) (*api.Task, []byte, error) {
	pctx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		pctx, cancel = context.WithTimeout(ctx, max(timeout-a.now().Sub(start), time.Second))
		defer cancel()
	}
	t, res, err := client.GetTask(pctx, id)
	if err != nil {
		if ctx.Err() == nil && errors.Is(pctx.Err(), context.DeadlineExceeded) {
			return nil, nil, errWaitDeadline
		}
		return nil, nil, err
	}
	return t, res.Body, nil
}

// transientPoll reports whether a failed poll says nothing lasting about the task or the key (a
// lost connection, a timeout, a rate limit, a server error), and how long the API asks to wait.
func transientPoll(err error) (wait time.Duration, transient bool) {
	var ae *api.Error
	if errors.As(err, &ae) {
		switch {
		case ae.Status == http.StatusTooManyRequests:
			return ae.RetryAfter, !ae.ZeroLimit()
		case ae.Status == http.StatusRequestTimeout, ae.Status >= 500:
			return ae.RetryAfter, true
		}
		return 0, false
	}
	var ne *api.NetworkError
	return 0, errors.As(err, &ne)
}

// keepsRunningHint is what to do after Ctrl-C while waiting: follow the task again, or, while it is
// still queued, cancel it for free (a started task can no longer be canceled).
func keepsRunningHint(t *api.Task) string {
	bin := brand.Binary
	if t.Status == "" {
		return "wait for it again: " + bin + " tasks wait " + t.ID
	}
	if t.Cancellable() {
		return "the task stays queued: " + bin + " tasks wait " + t.ID + "   (cancel it, free while queued: " + bin + " tasks cancel " + t.ID + ")"
	}
	return "the task keeps running: " + bin + " tasks wait " + t.ID
}

func (a *App) renderTaskSubmitted(t *api.Task) {
	st := a.out()
	est := ""
	if t.CostEstimate != nil {
		est = "  " + st.Dim(ui.GlyphDot+" estimate ") + ui.Money(*t.CostEstimate)
	}
	pos := ""
	if t.Status == "queued" && t.QueuePosition != nil && t.QueuedAt != nil {
		pos = st.Dim(fmt.Sprintf(" #%d", *t.QueuePosition))
	}
	fmt.Fprintf(a.Stdout, "  %s%s  %s  %s%s\n", st.Status(t.Status), pos, st.Bold(t.ID), st.Dim(t.Model), est)
	if !a.opts.quiet && a.Term.StdoutTTY {
		fmt.Fprintln(a.Stdout, "  "+st.Dim("follow it: ")+brand.Binary+" tasks wait "+t.ID)
		if t.Cancellable() {
			fmt.Fprintln(a.Stdout, "  "+st.Dim("cancel it while queued (free): ")+brand.Binary+" tasks cancel "+t.ID)
		}
	}
}

// renderTaskResult is the result card of a terminal task. downloadHint adds the "download: …" line
// when nothing was saved (the caller names the command itself when saving failed).
func (a *App) renderTaskResult(t *api.Task, saved []savedFile, downloadHint bool) {
	st := a.out()
	head := ""
	switch t.Status {
	case "succeeded":
		head = st.Success(ui.GlyphOK) + " " + st.Bold("Succeeded")
	case "failed":
		head = st.Danger(ui.GlyphFail) + " " + st.Bold("Failed")
	case "canceled":
		head = st.Dim(ui.GlyphFail + " Canceled")
	default:
		head = st.Status(t.Status)
	}
	parts := []string{head, st.Dim(t.Model)}
	if t.CompletedAt != nil && *t.CompletedAt >= t.CreatedAt {
		parts = append(parts, st.Dim(ui.Duration(time.Duration(*t.CompletedAt-t.CreatedAt)*time.Second)))
	}
	switch {
	case t.Cost != nil:
		parts = append(parts, st.AccentBold(ui.Money(*t.Cost)))
	case t.CostEstimate != nil:
		parts = append(parts, st.Dim("estimate ")+ui.Money(*t.CostEstimate))
	}
	fmt.Fprintln(a.Stdout, "  "+strings.Join(parts, "  "+st.Dim(ui.GlyphDot)+"  "))
	var kv ui.KV
	kv.Add("task", t.ID)
	switch t.Status {
	case "queued":
		q := "waiting for a free slot"
		if t.QueuePosition != nil {
			q = fmt.Sprintf("position %d  %s", *t.QueuePosition, st.Dim(ui.GlyphDot+" "+q))
		}
		kv.Add("queue", q)
		if t.QueuedAt != nil {
			kv.Add("queued", ui.Timestamp(*t.QueuedAt))
		}
	case "processing":
		kv.Add("progress", fmt.Sprintf("%d%%", t.Progress))
		if t.StartedAt != nil {
			kv.Add("started", ui.Timestamp(*t.StartedAt))
		}
	case "canceled":
		// A customer cancels only queued tasks (free); a canceled task that had started was stopped
		// by support and can carry a charge, so say why the head line may show one.
		if t.StartedAt != nil {
			kv.Add("started", ui.Timestamp(*t.StartedAt)+st.Dim("  "+ui.GlyphDot+" stopped by support after it started"))
		}
	}
	if t.Error != nil {
		kv.Add("error", a.text(t.Error.Message)+st.Dim("  ("+t.Error.Code+")"))
	}
	for _, r := range collectOutputs(t.Output) {
		link := st.Link(r.URL)
		if d := a.text(r.describe()); d != "" {
			link += st.Dim("  " + d)
		}
		kv.Add(r.Field, link)
	}
	for _, f := range saved {
		label := "saved"
		if f.Skipped {
			label = "kept"
		}
		kv.Add(label, displayPath(f.Path)+st.Dim("  "+ui.Bytes(f.Bytes)))
	}
	if len(t.Usage) > 0 {
		kv.Add("usage", usageText(t.Usage))
	}
	// A finished task keeps the estimate it was quoted: the charge in the head line reads against it
	// (the charge follows actual usage and can differ); its max_cost_estimate limited the estimate only.
	if t.Cost != nil && t.CostEstimate != nil {
		kv.Add("estimate", ui.Money(*t.CostEstimate))
	}
	if t.MaxCostEstimate != nil {
		kv.Add("estimate limit", ui.Money(*t.MaxCostEstimate))
	}
	if t.Status == "succeeded" && t.OutputExpired {
		kv.Add("expired", ui.Timestamp(t.ExpiresAt)+st.Dim("  "+ui.GlyphDot+" result files deleted"))
	} else if t.Status == "succeeded" && t.ExpiresAt > 0 {
		kv.Add("expires", ui.Timestamp(t.ExpiresAt))
	}
	_ = kv.Render(a.Stdout, st, "    ")
	if downloadHint && t.Status == "succeeded" && len(saved) == 0 && len(collectOutputs(t.Output)) > 0 && a.Term.StdoutTTY && !a.opts.quiet {
		fmt.Fprintln(a.Stdout, "    "+st.Dim("download: "+brand.Binary+" tasks download "+t.ID))
	}
}

func usageText(u map[string]float64) string {
	names := map[string]string{
		"output_seconds": "s output", "input_seconds": "s input", "images": "images", "megapixels": "MP", "megapixel_seconds": "MP·s",
		"input_tokens": "input tokens", "output_tokens": "output tokens", "characters": "characters",
		"audio_minutes": "min audio", "steps": "steps", "requests": "requests",
	}
	var parts []string
	for _, k := range sortedKeys(u) {
		label := names[k]
		if label == "" {
			label = strings.ReplaceAll(k, "_", " ")
		}
		parts = append(parts, schema.Format(u[k])+" "+label)
	}
	return strings.Join(parts, ", ")
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

// ---- synchronous media ------------------------------------------------------------------------

func (a *App) runSyncImage(ctx context.Context, client *api.Client, m *api.ModelDetail, input map[string]any, o *runOpts) error {
	live := a.live(a.withNote("Generating with "+m.ID, o.estimate))
	start := a.now()
	res, err := client.Generate(ctx, m.Endpoint, requestBody(m, input, "", nil, o.limit.usd, o.dryRun), o.idemKey)
	live.Stop()
	if err != nil {
		return err
	}
	if api.IsQuote(res.Body) {
		return a.renderQuote(m, res)
	}
	var out api.ImagesResponse
	if err := json.Unmarshal(res.Body, &out); err != nil {
		return unreadable(client, o.idemKey, err)
	}
	var refs []outputRef
	var saved []savedFile
	prefix := res.RequestID
	if prefix == "" {
		prefix = "image"
	}
	ext := ".png"
	if f, ok := input["output_format"].(string); ok && f != "" {
		ext = "." + strings.TrimPrefix(strings.ToLower(f), ".")
		if ext == ".jpeg" {
			ext = ".jpg"
		}
	}
	// The images are paid for: a file that cannot be written does not hide them. They are shown
	// first, then the error names the request and how to get them again without paying.
	var saveErr error
	dir, single := destination(o.output)
	names := nameSet{}
	for i, d := range out.Data {
		field := fmt.Sprintf("data[%d]", i)
		// An image that says what it is (the base and the layers of a layered image) is named so.
		stem := entryStem(d.Role, d.Name, d.Index)
		if stem == "" {
			stem = fmt.Sprint(i + 1)
		}
		switch {
		case d.URL != "":
			e := extFromURL(d.URL)
			refs = append(refs, outputRef{Field: field, URL: d.URL, Type: "image", Role: d.Role, Format: strings.TrimPrefix(e, "."), Name: names.free(stem + e)})
		case d.B64JSON != "" && saveErr == nil:
			name := resultName(single, prefix, names.free(stem+ext), i)
			f, err := saveBase64(d.B64JSON, dir, name, o.force, single == "")
			if err != nil {
				saveErr = err
				continue
			}
			saved = append(saved, f)
		}
	}
	if o.output != "" && len(refs) > 0 && saveErr == nil {
		s, err := a.saveOutputs(ctx, refs, o.output, prefix, o.force, nil)
		saved = append(saved, s...)
		saveErr = err
	}
	if a.jsonOut() {
		if err := a.printJSON(res.Body); err != nil {
			return err
		}
		if saveErr == nil {
			a.reportSaved(saved)
		}
		return a.syncSaveError(saveErr, res.RequestID, o)
	}
	st := a.out()
	n := len(out.Data)
	what := "image"
	if n != 1 {
		what = "images"
	}
	fmt.Fprintf(a.Stdout, "  %s %s  %s  %s  %s\n", st.Success(ui.GlyphOK), st.Bold(fmt.Sprintf("%d %s", n, what)), st.Dim(m.ID+"  "+ui.GlyphDot+"  "+ui.Duration(a.now().Sub(start))), st.Dim(ui.GlyphDot), st.AccentBold(ui.Money(out.Cost)))
	var kv ui.KV
	for _, r := range refs {
		kv.Add(r.Field, st.Link(r.URL))
	}
	for _, f := range saved {
		if f.Skipped {
			// An existing file is never replaced without --force: say so, as tasks do.
			kv.Add("kept", displayPath(f.Path)+st.Dim("  already exists; --force to replace"))
			continue
		}
		kv.Add("saved", displayPath(f.Path)+st.Dim("  "+ui.Bytes(f.Bytes)))
	}
	if res.RequestID != "" {
		kv.Add("request", st.Dim(res.RequestID))
	}
	if err := kv.Render(a.Stdout, st, "    "); err != nil {
		return err
	}
	return a.syncSaveError(saveErr, res.RequestID, o)
}

// syncSaveError wraps a failure to save the result of a synchronous request that ran and was
// charged: rerunning under the same idempotency key returns that result instead of paying again.
func (a *App) syncSaveError(err error, requestID string, o *runOpts) error {
	if err == nil {
		return nil
	}
	return &resultSaveError{err: err, requestID: requestID, idemKey: o.idemKey,
		hint: "get the same result without paying again: rerun the command with --idempotency-key " + o.idemKey + " (within 24 hours)"}
}

func (a *App) runGeneric(ctx context.Context, client *api.Client, m *api.ModelDetail, input map[string]any, o *runOpts) error {
	live := a.live(a.withNote("Running "+m.ID, o.estimate))
	res, err := client.Generate(ctx, m.Endpoint, requestBody(m, input, "", nil, o.limit.usd, o.dryRun), o.idemKey)
	live.Stop()
	if err != nil {
		return err
	}
	if api.IsQuote(res.Body) {
		return a.renderQuote(m, res)
	}
	return a.printJSON(res.Body)
}

// ---- help ---------------------------------------------------------------------------------------

// kindHelp lists the models a run kind accepts.
func (a *App) kindHelp(ctx context.Context, cmd *cobra.Command, kind string, fs *pflag.FlagSet) error {
	st := a.out()
	w := a.Stdout
	fmt.Fprintln(w, cmd.Short)
	fmt.Fprintln(w)
	fmt.Fprintln(w, st.Bold("Usage"))
	if kind == "embed" {
		fmt.Fprintf(w, "  %s run embed <model> <text>… [--dimensions n] [-o vectors.json] [options]\n", brand.Binary)
		fmt.Fprintln(w, "  "+st.Dim("one argument per text; \"-\" or a pipe reads one text per line. The vectors go to -o, or to a pipe."))
	} else {
		fmt.Fprintf(w, "  %s run %s <model> [prompt] [model flags] [options]\n", brand.Binary, kind)
		fmt.Fprintln(w, "  "+st.Dim("model flags come from the model's schema: "+brand.Binary+" run "+kind+" <model> --help"))
	}
	if err := a.setup(); err == nil {
		if client, err := a.client(true); err == nil {
			if list, _, err := client.ListModels(ctx, api.ListModelsParams{Locale: a.locale()}); err == nil {
				t := ui.Table{Columns: []ui.Column{{Title: "Model"}, {Title: "From", Align: ui.Right}, {Title: "", Glue: true}, {Title: "Name", Flex: true, Min: 10}}}
				for i := range list.Data {
					m := &list.Data[i]
					if kindOf(m) == kind || (kind == m.Modality && kindOf(m) == "upscale") {
						amount, unit := fromPrice(st, m.Pricing)
						t.Add(st.Accent(m.ID), amount, unit, a.text(m.DisplayName))
					}
				}
				if len(t.Rows) > 0 {
					fmt.Fprintln(w)
					fmt.Fprintln(w, st.Bold("Models"))
					_ = t.Render(w, st, a.tableWidth(), "  ")
				}
			}
		}
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, st.Bold("Options"))
	fmt.Fprint(w, flagUsages(onlyRunOptions(fs), st))
	return nil
}

func onlyRunOptions(fs *pflag.FlagSet) *pflag.FlagSet {
	out := pflag.NewFlagSet("opts", pflag.ContinueOnError)
	var probe runOpts
	probe.flags(out)
	res := pflag.NewFlagSet("opts", pflag.ContinueOnError)
	out.VisitAll(func(f *pflag.Flag) {
		if g := fs.Lookup(f.Name); g != nil && f.Name != "help" {
			res.AddFlag(g)
		}
	})
	// --dimensions of `run embed` is an option of the command, not one read from the model's schema.
	if g := fs.Lookup("dimensions"); g != nil {
		if _, fromSchema := g.Value.(*paramValue); !fromSchema {
			res.AddFlag(g)
		}
	}
	return res
}

// modelRunHelp prints the flags of one model, generated from its schema.
func (a *App) modelRunHelp(m *api.ModelDetail, kind string, params []schema.Param, fs *pflag.FlagSet) error {
	st := a.out()
	w := a.Stdout
	fmt.Fprintf(w, "%s  %s\n", st.Bold(a.text(m.DisplayName)), st.Dim(m.ID+"  "+ui.GlyphDot+"  from "+fromPriceText(m.Pricing)))
	if d := strings.TrimSpace(a.text(m.Description)); d != "" {
		width := a.Term.Width()
		if width <= 0 || width > 100 {
			width = 100
		}
		for _, l := range ui.Wrap(d, width-2) {
			fmt.Fprintln(w, st.Dim(l))
		}
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, st.Bold("Usage"))
	prompt := ""
	for _, p := range params {
		if p.Name == "prompt" {
			prompt = " [prompt]"
		}
	}
	if kind == "embed" {
		prompt = " <text>… | -"
	}
	fmt.Fprintf(w, "  %s run %s %s%s [flags]\n", brand.Binary, kind, m.ID, prompt)
	if len(params) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, st.Bold("Model parameters")+st.Dim("  (* required)"))
		_ = a.paramTable(params, m).Render(w, st, a.tableWidth(), "  ")
		width := a.Term.Width()
		if width <= 0 || width > 100 {
			width = 100
		}
		a.paramTexts(w, st, params, width)
		if slices.ContainsFunc(params, func(p schema.Param) bool { return p.Upload != "" }) {
			fmt.Fprintln(w, st.Dim("  Files: a path (uploaded for you), a file ID, or a URL that stays public until the run has finished."))
		}
	}
	if ex := exampleCommand(m); ex != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, st.Bold("Example"))
		fmt.Fprintln(w, "  "+st.Dim("$")+" "+ex)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, st.Bold("Options"))
	fmt.Fprint(w, flagUsages(onlyRunOptions(fs), st))
	if m.Endpoint == "/v1/tasks" {
		fmt.Fprintln(w, st.Dim("\nRuns as a task: the command waits and shows progress; Ctrl-C stops waiting, not the task."))
	}
	return nil
}

// ---- completion ---------------------------------------------------------------------------------

// completeRun completes model IDs, then the model's own flags and enum values.
func (a *App) completeRun(kind string) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
		if len(args) == 0 && !strings.HasPrefix(toComplete, "-") {
			return a.modelCompletions(cmd.Context(), kind), cobra.ShellCompDirectiveNoFileComp
		}
		if len(args) == 0 || a.setup() != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		client, err := a.client(true)
		if err != nil {
			return nil, cobra.ShellCompDirectiveDefault
		}
		m, _, err := client.GetModel(cmd.Context(), args[0], a.locale())
		if err != nil {
			return nil, cobra.ShellCompDirectiveDefault
		}
		params := schema.Params(m.InputSchema)
		// The flag whose value is being typed: "--resolution 7" or "--resolution=7". The shell keeps
		// the "--resolution=" itself, so both take bare values.
		flag, _, inline := strings.Cut(toComplete, "=")
		if !inline {
			flag = args[len(args)-1]
		}
		if strings.HasPrefix(flag, "--") && (inline || !strings.HasPrefix(toComplete, "-")) {
			for _, p := range params {
				if "--"+p.Flag == strings.ReplaceAll(flag, "_", "-") {
					if len(p.Enum) > 0 {
						return p.Enum, cobra.ShellCompDirectiveNoFileComp
					}
					if p.Upload != "" {
						return nil, cobra.ShellCompDirectiveDefault
					}
					return nil, cobra.ShellCompDirectiveNoFileComp
				}
			}
			return nil, cobra.ShellCompDirectiveDefault
		}
		var out []cobra.Completion
		var o runOpts
		fs := staticRunFlags(cmd, &o)
		for _, p := range params {
			if fs.Lookup(p.Flag) == nil {
				desc := p.TypeName()
				if r := p.Range(); r != "" {
					desc += "  " + r
				}
				out = append(out, cobra.CompletionWithDesc("--"+p.Flag, desc))
			}
		}
		fs.VisitAll(func(f *pflag.Flag) {
			_, usage := pflag.UnquoteUsage(f)
			out = append(out, cobra.CompletionWithDesc("--"+f.Name, usage))
		})
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}
