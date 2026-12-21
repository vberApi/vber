package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"go.vber.ai/cli/internal/brand"
	"go.vber.ai/cli/internal/ui"
	"go.vber.ai/cli/internal/webhook"
)

func newWebhooksCmd(a *App) *cobra.Command {
	c := &cobra.Command{
		Use:     "webhooks",
		Aliases: []string{"webhook"},
		Short:   "Verify webhook signatures",
	}
	c.AddCommand(newWebhooksVerifyCmd(a))
	return c
}

func newWebhooksVerifyCmd(a *App) *cobra.Command {
	var header, secretFile, payloadFile string
	var tolerance time.Duration
	c := &cobra.Command{
		Use:   "verify",
		Short: "Check a delivery's signature (payload on stdin)",
		Long: `Check that a webhook delivery was signed with your secret and is fresh. The raw request body
is read from standard input (or --payload-file) byte for byte; the secret comes from
$` + brand.EnvPrefix + `WEBHOOK_SECRET or --secret-file, never from the command line.

Exit code 0 means valid, 15 means the signature is malformed, stale or does not match.`,
		Example: `
export ` + brand.EnvPrefix + `WEBHOOK_SECRET=whsec_…
vber webhooks verify --header "t=1797000000,v1=5f2c…" < body.json
vber webhooks verify --header "` + brand.SignatureHeader + `: t=…,v1=…" --payload-file body.json --json`,
		Args: noArgs,
		RunE: func(*cobra.Command, []string) error {
			sig := strings.TrimSpace(header)
			if name, value, ok := strings.Cut(sig, ":"); ok && strings.EqualFold(strings.TrimSpace(name), brand.SignatureHeader) {
				sig = strings.TrimSpace(value)
			}
			if sig == "" {
				return usageErr("--header is required (the " + brand.SignatureHeader + " value)")
			}
			secret := a.env("WEBHOOK_SECRET")
			if secretFile != "" {
				b, err := os.ReadFile(secretFile)
				if err != nil {
					return usageErr(err.Error())
				}
				secret = strings.TrimSpace(string(b))
			}
			if secret == "" {
				return usageErr("no secret: set " + brand.EnvPrefix + "WEBHOOK_SECRET or pass --secret-file")
			}
			var body []byte
			var err error
			if payloadFile != "" {
				body, err = os.ReadFile(payloadFile)
			} else {
				if a.Term.StdinTTY {
					return usageErr("pipe the raw request body on standard input, or use --payload-file")
				}
				body, err = io.ReadAll(io.LimitReader(a.Stdin, 16<<20))
			}
			if err != nil {
				return err
			}
			res, verr := webhook.Verify(secret, sig, body, tolerance, a.now())
			var event struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			}
			_ = json.Unmarshal(body, &event)
			if verr != nil {
				if a.jsonOut() {
					_ = a.printJSON(map[string]any{"valid": false, "reason": reasonCode(verr), "message": verr.Error()})
				}
				return &signatureError{err: verr}
			}
			if a.jsonOut() {
				out := map[string]any{"valid": true, "timestamp": res.Timestamp.Unix(), "age_seconds": int(res.Age.Seconds())}
				if event.ID != "" {
					out["event_id"] = event.ID
				}
				if event.Type != "" {
					out["type"] = event.Type
				}
				return a.printJSON(out)
			}
			st := a.out()
			parts := []string{st.Success(ui.GlyphOK) + " " + st.Bold("Signature valid")}
			if event.Type != "" {
				parts = append(parts, ui.Sanitize(event.Type))
			}
			if event.ID != "" {
				parts = append(parts, st.Dim(ui.Sanitize(event.ID)))
			}
			parts = append(parts, st.Dim("signed "+ui.Duration(absDur(res.Age))+" ago"))
			fmt.Fprintln(a.Stdout, "  "+strings.Join(parts, "  "+st.Dim(ui.GlyphDot)+"  "))
			return nil
		},
	}
	f := c.Flags()
	f.StringVar(&header, "header", "", "the "+brand.SignatureHeader+" header value (\"t=…,v1=…\")")
	f.StringVar(&secretFile, "secret-file", "", "read the signing secret from this file")
	f.StringVar(&payloadFile, "payload-file", "", "read the raw body from this file instead of stdin")
	f.DurationVar(&tolerance, "tolerance", 5*time.Minute, "maximum age of the signature")
	return c
}

func reasonCode(err error) string {
	switch {
	case errors.Is(err, webhook.ErrMalformed):
		return "malformed"
	case errors.Is(err, webhook.ErrStale):
		return "stale"
	}
	return "mismatch"
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
