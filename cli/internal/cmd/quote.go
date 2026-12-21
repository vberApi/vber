package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/schema"
	"go.vber.ai/cli/internal/ui"
)

func newQuoteCmd(a *App) *cobra.Command {
	var input string
	var params []string
	var spend spendOpts
	c := &cobra.Command{
		Use:   "quote <model>",
		Short: "Price a request without running it (dry run, never charged)",
		Long: `Price a request without running it. The input is validated exactly like a real call and
its conservative estimate is returned. Nothing is executed or charged. The charge of the real run
is the price of what the model actually used: usually lower than the estimate, and higher only when
the model produces more than requested, unless the run carries a cap. --max-cost (or a profile
max_cost) is that cap: the charge never exceeds it, the quote is the one of the capped request, and
an estimate above the cap is refused exactly like the real call. Local file paths in media inputs
are uploaded first (uploads are free).`,
		Example: `
vber quote <video-model-id> --input '{"prompt":"a red fox in snow","duration":10,"resolution":"1080p"}'
vber quote <image-model-id> --input @request.json
vber quote <chat-model-id> -p messages='[{"role":"user","content":"hi"}]' --max-cost 0.05
vber quote <upscale-model-id> -p video_url=./clip.mp4 -p resolution=4k --json`,
		Args:              exactArgs(1, "one model ID"),
		ValidArgsFunction: a.completeModels(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			in, err := a.readInput(input)
			if err != nil {
				return err
			}
			if err := parseParams(in, params); err != nil {
				return err
			}
			capped, err := a.resolveCap(spend.maxCost)
			if err != nil {
				return err
			}
			client, err := a.client(false)
			if err != nil {
				return err
			}
			m, _, err := client.GetModel(ctx, args[0], a.locale())
			if err != nil {
				return err
			}
			if m.Endpoint == "/v1/audio/transcriptions" {
				return usageHint("transcription models are priced from the uploaded audio", "use: vber run audio "+m.ID+" --file <audio> --dry-run")
			}
			a.warnRetiring(m)
			sp := schema.Params(m.InputSchema)
			files, err := findLocalFiles(sp, in)
			if err != nil {
				return err
			}
			if err := a.uploadLocalFiles(ctx, client, files, in); err != nil {
				return err
			}
			live := a.live("Pricing " + m.ID)
			res, err := client.Generate(ctx, m.Endpoint, requestBody(m, in, "", nil, capped.usd, true), "")
			live.Stop()
			if err != nil {
				return err
			}
			return a.renderQuote(m, res)
		},
	}
	c.Flags().StringVarP(&input, "input", "i", "", "model input as JSON, @file or - (stdin)")
	c.Flags().StringArrayVarP(&params, "param", "p", nil, "set one input field: key=value (repeatable; JSON values allowed)")
	spend.flags(c.Flags(), false)
	return c
}

func (a *App) renderQuote(m *api.ModelDetail, res *api.Response) error {
	var q api.Quote
	if err := json.Unmarshal(res.Body, &q); err != nil || q.Object != "quote" {
		return fmt.Errorf("unexpected answer to a dry run")
	}
	if a.jsonOut() {
		return a.printJSON(res.Body)
	}
	st := a.out()
	// An estimate, not a maximum: the charge is the price of what the model actually used, and only
	// max_cost bounds it (a "yes" at the confirmation before a run sends the estimate as max_cost).
	fmt.Fprintf(a.Stdout, "  %s  %s  %s\n", st.Dim("Estimate"), st.AccentBold(ui.Money(q.CostEstimate)), st.Dim(strings.ToUpper(q.Currency)))
	if !a.opts.quiet && a.Term.StdoutTTY {
		parts := []string{m.ID}
		if q.ChargeBasis == "actual_usage" {
			parts = append(parts, "charged on actual usage")
		}
		if q.MaxCost != nil && *q.MaxCost != "" {
			parts = append(parts, "never above "+ui.Money(*q.MaxCost))
		} else {
			parts = append(parts, "set --max-cost to cap it")
		}
		parts = append(parts, "nothing was run or charged")
		fmt.Fprintln(a.Stdout, "  "+st.Dim(strings.Join(parts, "  "+ui.GlyphDot+"  ")))
	}
	return nil
}
