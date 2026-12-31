package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/ui"
)

// embedInput maps the words after the model to the texts to embed: one word group is one text,
// several arguments are several texts, and "-" (or a pipe without arguments) reads standard input,
// one text per non-empty line. Texts given with --input or -p input=… are left as they are.
func (a *App) embedInput(input map[string]any, words []string, stdinUsed bool) error {
	readStdin := false
	if n := len(words); n > 0 && words[n-1] == "-" {
		readStdin, words = true, words[:n-1]
	} else if n == 0 && input["input"] == nil && !a.Term.StdinTTY && !stdinUsed && a.Stdin != nil {
		readStdin = true
	}
	texts := append([]string(nil), words...)
	if readStdin {
		if stdinUsed {
			return usageErr("standard input is already used by --input -")
		}
		b, err := io.ReadAll(io.LimitReader(a.Stdin, 8<<20))
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if s := strings.TrimSpace(line); s != "" {
				texts = append(texts, s)
			}
		}
	}
	switch {
	case len(texts) == 0 && input["input"] == nil:
		return usageHint("no text to embed", "pass it as an argument (one argument per text), or pipe one text per line")
	case len(texts) == 0:
		return nil
	case input["input"] != nil:
		return usageErr("the text is given twice: as an argument and as input")
	case len(texts) == 1:
		input["input"] = texts[0]
	default:
		list := make([]any, len(texts))
		for i, t := range texts {
			list[i] = t
		}
		input["input"] = list
	}
	return nil
}

// runEmbed runs an embedding model. The vectors are data for a program: they go to -o, or to
// standard output when it is piped or --json is set; a terminal gets a one-line summary instead of
// thousands of numbers.
func (a *App) runEmbed(ctx context.Context, client *api.Client, m *api.ModelDetail, input map[string]any, o *runOpts) error {
	live := a.live(a.withNote("Embedding with "+m.ID, o.estimate))
	res, err := client.Generate(ctx, m.Endpoint, requestBody(m, input, "", nil, o.limit.usd, o.dryRun), o.idemKey)
	live.Stop()
	if err != nil {
		return err
	}
	if api.IsQuote(res.Body) {
		return a.renderQuote(m, res)
	}
	if o.output != "" {
		// Paid for: a file that cannot be written is reported with the key that returns the same
		// vectors without paying again.
		if err := a.writeText(o.output, res.Body, o.force); err != nil {
			return a.syncSaveError(err, res.RequestID, o)
		}
	}
	if a.jsonOut() || (o.output == "" && !a.Term.StdoutTTY) {
		return a.printJSON(res.Body)
	}
	var doc struct {
		Data []struct {
			Embedding json.RawMessage `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int    `json:"prompt_tokens"`
			Cost         string `json:"cost"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(res.Body, &doc)
	dims := 0
	if len(doc.Data) > 0 {
		var vec []json.RawMessage
		if json.Unmarshal(doc.Data[0].Embedding, &vec) == nil {
			dims = len(vec)
		}
	}
	cost := doc.Usage.Cost
	if cost == "" {
		cost = res.Cost
	}
	st := a.out()
	line := fmt.Sprintf("%d vector(s)", len(doc.Data))
	if dims > 0 {
		line += fmt.Sprintf(" %s %d dimensions", ui.GlyphDot, dims)
	}
	line += fmt.Sprintf(" %s %d tokens", ui.GlyphDot, doc.Usage.PromptTokens)
	fmt.Fprintf(a.Stdout, "  %s %s  %s  %s\n", st.Success(ui.GlyphOK), st.Bold("Embedded"), st.Dim(line+"  "+ui.GlyphDot), st.AccentBold(ui.Money(cost)))
	if o.output == "" {
		a.note("the vectors are not shown in a terminal: save them with -o vectors.json, or pipe the output")
	}
	return nil
}
