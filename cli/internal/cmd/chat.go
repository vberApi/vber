package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/schema"
	"go.vber.ai/cli/internal/ui"
)

type chatOpts struct {
	system      string
	messages    string
	attachments []attachment
	maxTokens   int
	temperature float64
	topP        float64
	effort      string
	seed        int
	noStream    bool
	reasoning   bool
	dryRun      bool
	idemKey     string
	spend       spendOpts
	limit       estimateLimit // resolved max_cost_estimate
}

func newRunChatCmd(a *App) *cobra.Command {
	var o chatOpts
	c := &cobra.Command{
		Use:   "chat <model> [prompt]",
		Short: "Chat with a text model (streams the answer)",
		Long: `Chat with a text model. The answer streams to the terminal as it is generated. Without a
prompt (and with a terminal) an interactive conversation starts; with a pipe, standard input is the
prompt. Beside a prompt, piped input is only read with a trailing "-", which appends it to the prompt.`,
		Example: `
vber models list --modality text      # the chat model IDs and their prices
vber run chat <chat-model-id> "Write a haiku about a mosaic"
git diff | vber run chat <chat-model-id> "Review this change:" --max-tokens 800 --max-cost-estimate 0.05 -
vber run chat <chat-model-id> --image ./chart.png "What does this chart show?"
vber run chat <chat-model-id> --file ./report.pdf "Summarise this report"
vber run chat <chat-model-id> "Summarise" --messages @history.json --json`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: a.completeModels("chat"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runChat(cmd, args[0], args[1:], &o)
		},
	}
	f := c.Flags()
	f.StringVarP(&o.system, "system", "s", "", "system instruction")
	f.StringVar(&o.messages, "messages", "", "prior conversation as a JSON array of messages: `json|@file|-`")
	f.Var(&attachFlag{&o.attachments, "image"}, "image", "attach an image by `path|url` (repeatable)")
	f.Var(&attachFlag{&o.attachments, "video"}, "video", "attach a video by `path|url` (repeatable)")
	f.Var(&attachFlag{&o.attachments, "file"}, "file", "attach a document (PDF, text, Markdown, CSV, DOCX, PPTX, XLSX) by `path|url` (repeatable)")
	f.IntVar(&o.maxTokens, "max-tokens", 0, "maximum output tokens")
	f.Float64Var(&o.temperature, "temperature", -1, "sampling temperature")
	f.Float64Var(&o.topP, "top-p", -1, "nucleus sampling")
	f.StringVar(&o.effort, "reasoning-effort", "", "reasoning `level`: minimal, low, medium or high")
	f.IntVar(&o.seed, "seed", -1, "sampling seed")
	f.BoolVar(&o.noStream, "no-stream", false, "wait for the whole answer instead of streaming")
	f.BoolVar(&o.reasoning, "show-reasoning", false, "print the model's reasoning text (dim, on stderr)")
	f.BoolVar(&o.dryRun, "dry-run", false, "price the request without running it")
	f.StringVar(&o.idemKey, "idempotency-key", "", "retry-safety `key` for this exact request (default: random)")
	o.spend.flags(f, true)
	_ = c.RegisterFlagCompletionFunc("reasoning-effort", cobra.FixedCompletions([]string{"minimal", "low", "medium", "high"}, cobra.ShellCompDirectiveNoFileComp))
	for _, n := range []string{"temperature", "top-p", "seed"} {
		c.Flags().Lookup(n).DefValue = ""
	}
	return c
}

func (a *App) runChat(cmd *cobra.Command, model string, words []string, o *chatOpts) error {
	ctx := cmd.Context()
	client, err := a.client(false)
	if err != nil {
		return err
	}
	if o.limit, err = a.resolveLimit(o.spend.maxCostEstimate); err != nil {
		return err
	}
	var history []any
	if o.messages != "" {
		raw, err := a.readSpec(o.messages)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &history); err != nil {
			return usageErr("--messages must be a JSON array of {role, content} objects: " + err.Error())
		}
	}
	// A trailing "-" splices standard input after the prompt ("git diff | vber run chat m 'Review:' -");
	// with no prompt at all, piped standard input is the prompt.
	readStdin := false
	if n := len(words); n > 0 && words[n-1] == "-" {
		readStdin, words = true, words[:n-1]
	} else if n == 0 && !a.Term.StdinTTY && o.messages != "-" && a.Stdin != nil {
		readStdin = true
	}
	prompt := strings.Join(words, " ")
	if readStdin {
		if o.messages == "-" {
			return usageErr("standard input is already used by --messages -")
		}
		b, err := io.ReadAll(io.LimitReader(a.Stdin, 8<<20))
		if err != nil {
			return err
		}
		if s := strings.TrimSpace(string(b)); s != "" {
			if prompt != "" {
				prompt += "\n\n"
			}
			prompt += s
		}
	}
	files, err := a.chatFiles(ctx, client, o.attachments)
	if err != nil {
		return err
	}
	base := []any{}
	if o.system != "" {
		base = append(base, map[string]any{"role": "system", "content": o.system})
	}
	base = append(base, history...)

	if prompt == "" && len(history) == 0 {
		if a.Term.StdinTTY && a.Term.StdoutTTY && !a.jsonOut() {
			return a.chatREPL(ctx, client, model, base, files, o)
		}
		return usageHint("no prompt", "pass it as an argument, pipe it on standard input, or use --messages")
	}
	msgs := base
	if prompt != "" || len(files) > 0 {
		msgs = append(msgs, userMessage(prompt, files))
	}
	_, err = a.chatTurn(ctx, client, model, msgs, o, false)
	return err
}

func (a *App) readSpec(spec string) ([]byte, error) {
	switch {
	case spec == "-":
		return io.ReadAll(io.LimitReader(a.Stdin, 16<<20))
	case strings.HasPrefix(spec, "@"):
		b, err := os.ReadFile(strings.TrimPrefix(spec, "@"))
		if err != nil {
			return nil, usageErr(err.Error())
		}
		return b, nil
	}
	return []byte(spec), nil
}

func userMessage(prompt string, files []any) map[string]any {
	if len(files) == 0 {
		return map[string]any{"role": "user", "content": prompt}
	}
	parts := []any{}
	if prompt != "" {
		parts = append(parts, map[string]any{"type": "text", "text": prompt})
	}
	return map[string]any{"role": "user", "content": append(parts, files...)}
}

// attachment is a file given to a chat message: kind is the flag it came by (image, video, file).
type attachment struct{ kind, ref string }

// attachFlag collects the attachments of one flag, in the order all of them were given.
type attachFlag struct {
	list *[]attachment
	kind string
}

func (f *attachFlag) Set(ref string) error {
	*f.list = append(*f.list, attachment{f.kind, ref})
	return nil
}
func (f *attachFlag) Type() string   { return "path|url" }
func (f *attachFlag) String() string { return "" }

// chatFiles uploads local attachments and returns the content parts of all of them.
func (a *App) chatFiles(ctx context.Context, client *api.Client, list []attachment) ([]any, error) {
	var parts []any
	for _, f := range list {
		input := map[string]any{f.kind: f.ref}
		files, err := findLocalFiles([]schema.Param{{Name: f.kind, Flag: f.kind, Upload: f.kind}}, input)
		if err != nil {
			return nil, err
		}
		if err := a.uploadLocalFiles(ctx, client, files, input); err != nil {
			return nil, err
		}
		ref := input[f.kind].(string) //nolint:forcetypeassert // set above, or by uploadLocalFiles
		switch {
		case f.kind != "file":
			parts = append(parts, map[string]any{"type": f.kind + "_url", f.kind + "_url": map[string]any{"url": ref}})
		case isFileID(ref):
			parts = append(parts, map[string]any{"type": "file", "file": map[string]any{"file_id": ref}})
		default:
			parts = append(parts, map[string]any{"type": "file", "file": map[string]any{"file_data": ref}})
		}
	}
	return parts, nil
}

func (o *chatOpts) body(model string, msgs []any, stream bool) map[string]any {
	b := map[string]any{"model": model, "messages": msgs}
	if stream {
		b["stream"] = true
	}
	if o.maxTokens > 0 {
		b["max_tokens"] = o.maxTokens
	}
	if o.temperature >= 0 {
		b["temperature"] = o.temperature
	}
	if o.topP >= 0 {
		b["top_p"] = o.topP
	}
	if o.seed >= 0 {
		b["seed"] = o.seed
	}
	if o.effort != "" {
		b["reasoning_effort"] = o.effort
	}
	if o.limit.usd != "" {
		b["max_cost_estimate"] = o.limit.usd
	}
	if o.dryRun {
		b["dry_run"] = true
	}
	return b
}

// chatTurn runs one request and returns the assistant's text.
func (a *App) chatTurn(ctx context.Context, client *api.Client, model string, msgs []any, o *chatOpts, repl bool) (string, error) {
	estimate := ""
	if !o.dryRun {
		quote := o.body(model, msgs, false)
		quote["dry_run"] = true
		chk, err := a.confirmSpend(ctx, client, model, "/v1/chat/completions", quote, o.spend.yes)
		if err != nil {
			return "", err
		}
		estimate = chk.note
		if chk.confirmed != "" {
			// This turn is sent with the estimate confirmed for it as its limit; the next turn is priced anew.
			prev, prevApp := o.limit, a.limit
			o.limit = chk.limit(o.limit)
			a.limit = o.limit
			defer func() { o.limit, a.limit = prev, prevApp }()
		}
	}
	// Chosen here so that every failure after the request was sent can name it.
	key := o.idemKey
	if key == "" {
		key = api.NewIdempotencyKey()
	}
	if o.dryRun || o.noStream || a.jsonOut() {
		live := a.live(a.withNote("Thinking", estimate))
		res, err := client.Generate(ctx, "/v1/chat/completions", o.body(model, msgs, false), key)
		live.Stop()
		if err != nil {
			return "", err
		}
		if api.IsQuote(res.Body) {
			return "", a.renderQuote(&api.ModelDetail{Model: api.Model{ID: model}}, res)
		}
		if a.jsonOut() {
			return "", a.printJSON(res.Body)
		}
		var cc api.ChatCompletion
		if err := json.Unmarshal(res.Body, &cc); err != nil {
			return "", unreadable(client, key, err)
		}
		text := ""
		if len(cc.Choices) > 0 {
			ch := cc.Choices[0]
			if o.reasoning && ch.Message.ReasoningContent != nil {
				fmt.Fprintln(a.Stderr, a.errs().Dim(ui.Sanitize(*ch.Message.ReasoningContent)))
			}
			if ch.Message.Content != nil {
				text = *ch.Message.Content
			} else if ch.Message.Refusal != nil {
				text = *ch.Message.Refusal
			}
		}
		fmt.Fprintln(a.Stdout, a.text(text))
		a.chatFooter(cc.Usage, res.RequestID, finishOf(cc), o.limit.usd != "", repl)
		return text, nil
	}

	h := http.Header{}
	h.Set("Idempotency-Key", key)
	live := a.live(a.withNote("Thinking", estimate))
	resp, err := client.Open(ctx, api.Request{Method: http.MethodPost, Path: "/v1/chat/completions", Body: o.body(model, msgs, true), Header: h, Idempotent: true})
	if err != nil {
		live.Stop()
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	reqID := resp.Header.Get("X-Request-Id")
	sse := api.NewSSEReader(resp.Body)
	var text strings.Builder
	var usage *api.ChatUsage
	finish := ""
	started, inReasoning := false, false
	w := bufio.NewWriter(a.Stdout)
	defer func() { _ = w.Flush() }()
	for {
		data, err := sse.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			live.Stop()
			return text.String(), cutOff(ctx, client, key, err)
		}
		var ch api.ChatChunk
		if err := json.Unmarshal(data, &ch); err != nil {
			continue
		}
		if ch.Usage != nil {
			usage = ch.Usage
		}
		if ch.Error != nil {
			live.Stop()
			_ = w.Flush()
			if started {
				fmt.Fprintln(a.Stdout)
			}
			if ch.Error.RequestID == "" {
				ch.Error.RequestID = reqID
			}
			// A stream that fails after delivering output is charged for it: the usage chunk before
			// the error event carries that cost (the same amount a rerun under key replays in X-Cost).
			if usage != nil && ch.Error.Cost == "" {
				ch.Error.Cost = usage.Cost
			}
			if ch.Error.Type == "api_error" && !charged(ch.Error.Cost) {
				ch.Error.Status = http.StatusBadGateway // the event carries none; hints go by it
				return text.String(), &api.UnansweredError{Err: ch.Error, IdempotencyKey: key, Sent: true, Host: client.Host()}
			}
			return text.String(), ch.Error
		}
		for _, c := range ch.Choices {
			if c.Delta.ReasoningContent != nil && *c.Delta.ReasoningContent != "" {
				if o.reasoning {
					live.Stop()
					inReasoning = true
					fmt.Fprint(a.Stderr, a.errs().Dim(ui.Sanitize(*c.Delta.ReasoningContent)))
				} else {
					live.Set("Reasoning")
				}
			}
			piece := ""
			if c.Delta.Content != nil {
				piece = *c.Delta.Content
			} else if c.Delta.Refusal != nil {
				piece = *c.Delta.Refusal
			}
			if piece != "" {
				if !started {
					live.Stop()
					if inReasoning {
						fmt.Fprint(a.Stderr, "\n\n")
					}
					started = true
				}
				text.WriteString(piece)
				_, _ = w.WriteString(a.text(piece))
				if a.Term.StdoutTTY {
					_ = w.Flush()
				}
			}
			if c.FinishReason != nil {
				finish = *c.FinishReason
			}
		}
	}
	live.Stop()
	_ = w.Flush()
	if started && !strings.HasSuffix(text.String(), "\n") {
		fmt.Fprintln(a.Stdout)
	}
	a.chatFooter(usage, reqID, finish, o.limit.usd != "", repl)
	return text.String(), nil
}

func finishOf(cc api.ChatCompletion) string {
	if len(cc.Choices) > 0 {
		return cc.Choices[0].FinishReason
	}
	return ""
}

// chatFooter prints tokens and cost on stderr (people only; never in pipes). A chat sent with a
// max_cost_estimate and no max_tokens has its output limit lowered to what the amount affords, so it
// can end with finish reason "length" for that reason too.
func (a *App) chatFooter(u *api.ChatUsage, reqID, finish string, limited, repl bool) {
	if !a.Term.StderrTTY || a.opts.quiet {
		return
	}
	st := a.errs()
	var parts []string
	if u != nil {
		parts = append(parts, fmt.Sprintf("%d in", u.PromptTokens), fmt.Sprintf("%d out", u.CompletionTokens))
		if u.CompletionTokensDetails != nil && u.CompletionTokensDetails.ReasoningTokens > 0 {
			parts = append(parts, fmt.Sprintf("%d reasoning", u.CompletionTokensDetails.ReasoningTokens))
		}
		if d := u.PromptTokensDetails; d != nil && d.CachedTokens+d.CachedAudioTokens > 0 {
			parts = append(parts, fmt.Sprintf("%d cached", d.CachedTokens+d.CachedAudioTokens))
		}
	}
	if finish == "length" {
		if limited {
			parts = append(parts, st.Warning("cut at the token limit (max-tokens, or what the estimate limit affords)"))
		} else {
			parts = append(parts, st.Warning("cut at the token limit"))
		}
	}
	if finish == "content_filter" {
		parts = append(parts, st.Warning("stopped by the content filter"))
	}
	if !repl && reqID != "" {
		parts = append(parts, reqID)
	}
	line := st.Dim(strings.Join(parts, "  "+ui.GlyphDot+"  "))
	if u != nil && u.Cost != "" {
		line += st.Dim("  "+ui.GlyphDot+"  ") + st.Accent(ui.Money(u.Cost))
	}
	fmt.Fprintln(a.Stderr, "  "+line)
}

// chatREPL is an interactive multi-turn conversation.
func (a *App) chatREPL(ctx context.Context, client *api.Client, model string, base []any, files []any, o *chatOpts) error {
	st := a.errs()
	fmt.Fprintf(a.Stderr, "  %s %s  %s\n", st.Accent("◆"), st.Bold(model), st.Dim("/reset clears the conversation · /exit or Ctrl-D quits"))
	msgs := append([]any{}, base...)
	in := a.stdinReader()
	for {
		fmt.Fprint(a.Stderr, "\n"+st.Accent("› "))
		line, err := in.ReadString('\n')
		if errors.Is(err, io.EOF) {
			fmt.Fprintln(a.Stderr)
			break
		}
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		switch line {
		case "":
			continue
		case "/exit", "/quit":
			return a.replBye()
		case "/reset":
			msgs = append([]any{}, base...)
			fmt.Fprintln(a.Stderr, "  "+st.Dim("conversation cleared"))
			continue
		}
		msgs = append(msgs, userMessage(line, files))
		files = nil
		fmt.Fprintln(a.Stderr)
		reply, err := a.chatTurn(ctx, client, model, msgs, o, true)
		if err != nil {
			if ctx.Err() != nil {
				return a.replBye()
			}
			if errors.Is(err, errDeclined) {
				fmt.Fprintln(a.Stderr, "  "+st.Dim("not sent; nothing was charged"))
				msgs = msgs[:len(msgs)-1]
				continue
			}
			var ae *api.Error
			if errors.As(err, &ae) {
				// The bare API error: "rerun the same command" is no advice inside a conversation.
				msg, hint, _ := a.describe(ctx, ae)
				fmt.Fprintf(a.Stderr, "  %s %s\n", st.Danger(ui.GlyphFail), ui.Sanitize(msg))
				if hint != "" {
					fmt.Fprintf(a.Stderr, "    %s %s\n", st.Accent(ui.GlyphArrow), hint)
				}
				msgs = msgs[:len(msgs)-1]
				continue
			}
			return err
		}
		msgs = append(msgs, map[string]any{"role": "assistant", "content": reply})
	}
	return a.replBye()
}

func (a *App) replBye() error {
	fmt.Fprintln(a.Stderr, "  "+a.errs().Dim("bye · usage so far: "+brand.Binary+" usage"))
	return nil
}
