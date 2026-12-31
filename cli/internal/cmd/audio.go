package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/config"
	"go.vber.ai/cli/internal/schema"
	"go.vber.ai/cli/internal/ui"
)

var speechTypes = map[string]string{
	"mp3": ".mp3", "opus": ".opus", "aac": ".aac", "flac": ".flac", "wav": ".wav", "pcm": ".pcm",
}

// runSpeech writes synthesised audio to --output, to a new file in the current directory, or —
// when standard output is a pipe — to standard output. Audio never goes to a terminal.
func (a *App) runSpeech(ctx context.Context, client *api.Client, m *api.ModelDetail, input map[string]any, o *runOpts) error {
	if o.dryRun {
		live := a.live("Pricing " + m.ID)
		res, err := client.Generate(ctx, m.Endpoint, requestBody(m, input, "", nil, o.limit.usd, true), o.idemKey)
		live.Stop()
		if err != nil {
			return err
		}
		return a.renderQuote(m, res)
	}
	format, _ := input["response_format"].(string)
	if format == "" {
		format = "mp3"
	}
	h := http.Header{}
	key := o.idemKey
	if key == "" {
		key = api.NewIdempotencyKey()
	}
	h.Set("Idempotency-Key", key)
	live := a.live(a.withNote("Synthesising with "+m.ID, o.estimate))
	resp, err := client.Open(ctx, api.Request{Method: http.MethodPost, Path: m.Endpoint, Body: requestBody(m, input, "", nil, o.limit.usd, false), Header: h, Idempotent: true})
	if err != nil {
		live.Stop()
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	cost, reqID := resp.Header.Get("X-Cost"), resp.Header.Get("X-Request-Id")

	body := &readTracker{r: resp.Body}
	toStdout := o.output == "" && !a.Term.StdoutTTY && !a.jsonOut()
	if toStdout {
		_, err := io.Copy(a.Stdout, body)
		live.Stop()
		if err != nil && body.err != nil {
			return cutOff(ctx, client, key, body.err)
		}
		return err
	}
	dest := expandHome(o.output)
	if dest == "" || isDir(dest) {
		ext := speechTypes[format]
		if ext == "" {
			ext = ".audio"
		}
		name := "speech-" + strconv.FormatInt(a.now().Unix(), 10) + ext
		if reqID != "" {
			name = api.SafeFilename(reqID + ext)
		}
		dest = filepath.Join(dirOr(dest), name)
	}
	if !o.force {
		// An explicit -o file was checked before the request; a name taken since, or a derived
		// name already in use, gets a free name beside it: the audio is paid for and cannot be
		// fetched again, so it is never dropped.
		dest = freePath(dest)
	}
	// The audio is paid for: a file that cannot be written is reported with the request and the
	// key that returns the same audio without paying again.
	tmp := dest + ".part"
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		live.Stop()
		return a.syncSaveError(err, reqID, o)
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644) //nolint:gosec // G302: an ordinary user output file
	if err != nil {
		live.Stop()
		return a.syncSaveError(err, reqID, o)
	}
	n, copyErr := io.Copy(f, body)
	closeErr := f.Close()
	live.Stop()
	if copyErr != nil {
		_ = os.Remove(tmp)
		if body.err != nil {
			return cutOff(ctx, client, key, body.err)
		}
		return a.syncSaveError(copyErr, reqID, o)
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return a.syncSaveError(closeErr, reqID, o)
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return a.syncSaveError(err, reqID, o)
	}
	if a.jsonOut() {
		return a.printJSON(map[string]any{"object": "speech", "model": m.ID, "path": dest, "bytes": n, "format": format, "cost": cost, "currency": "USD", "request_id": reqID})
	}
	st := a.out()
	fmt.Fprintf(a.Stdout, "  %s %s %s  %s  %s\n", st.Success(ui.GlyphOK), st.Bold("Saved"), displayPath(dest), st.Dim(ui.Bytes(n)+"  "+ui.GlyphDot), st.AccentBold(ui.Money(cost)))
	return nil
}

func isDir(p string) bool {
	st, err := os.Stat(expandHome(p))
	return err == nil && st.IsDir()
}

func dirOr(p string) string {
	if p == "" {
		return "."
	}
	return expandHome(p)
}

// runTranscription sends the audio as multipart/form-data (the endpoint takes the bytes, not a URL).
func (a *App) runTranscription(ctx context.Context, client *api.Client, m *api.ModelDetail, input map[string]any, files []localFile, o *runOpts) error {
	fileParams := map[string]string{}
	for _, f := range files {
		if f.index >= 0 {
			return usageErrf("--%s takes one file", schema.FlagName(f.param))
		}
		fileParams[f.param] = f.path
	}
	if len(fileParams) == 0 {
		return usageErr("give the audio file as a local path (e.g. --file ./meeting.mp3)")
	}
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := writeMultipart(mw, m.ID, input, fileParams, o.limit.usd, o.dryRun)
		if err == nil {
			err = mw.Close()
		}
		_ = pw.CloseWithError(err)
	}()
	h := http.Header{}
	key := o.idemKey
	if key == "" {
		key = api.NewIdempotencyKey()
	}
	h.Set("Idempotency-Key", key)
	live := a.live("Transcribing with " + m.ID)
	res, err := client.Do(ctx, api.Request{Method: http.MethodPost, Path: m.Endpoint, Body: pr, Content: mw.FormDataContentType(), Header: h, DryRun: o.dryRun}, nil)
	live.Stop()
	if err != nil {
		return err
	}
	if api.IsQuote(res.Body) {
		return a.renderQuote(m, res)
	}
	ct := res.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		// text, srt and vtt formats: the body is the transcript itself.
		if o.output != "" {
			if err := a.writeText(o.output, res.Body, o.force); err != nil {
				_, _ = a.Stdout.Write(res.Body) // paid for: shown rather than lost
				return a.syncSaveError(err, res.RequestID, o)
			}
			return nil
		}
		_, err := a.Stdout.Write(res.Body)
		return err
	}
	var tr api.Transcription
	if err := json.Unmarshal(res.Body, &tr); err != nil {
		return unreadable(client, key, err)
	}
	var saveErr error
	if o.output != "" {
		saveErr = a.writeText(o.output, res.Body, o.force)
	}
	if a.jsonOut() {
		if err := a.printJSON(res.Body); err != nil {
			return err
		}
		return a.syncSaveError(saveErr, res.RequestID, o)
	}
	fmt.Fprintln(a.Stdout, a.text(strings.TrimSpace(tr.Text)))
	if a.Term.StderrTTY && !a.opts.quiet {
		st := a.errs()
		meta := []string{}
		if tr.Language != "" {
			meta = append(meta, tr.Language)
		}
		if tr.Duration > 0 {
			meta = append(meta, schema.Format(tr.Duration)+" s")
		}
		meta = append(meta, ui.Money(tr.Cost))
		fmt.Fprintln(a.Stderr, "  "+st.Dim(strings.Join(meta, "  "+ui.GlyphDot+"  ")))
	}
	return a.syncSaveError(saveErr, res.RequestID, o)
}

// writeText saves a paid transcript. An existing -o file was refused before the request; one that
// appeared since is kept and the transcript goes to a free name beside it.
func (a *App) writeText(dest string, body []byte, force bool) error {
	dest = expandHome(dest)
	if !force {
		dest = freePath(dest)
	}
	if err := config.WriteFileAtomic(dest, body, 0o644); err != nil {
		return err
	}
	a.reportSaved([]savedFile{{Path: dest, Bytes: int64(len(body))}})
	return nil
}

func writeMultipart(mw *multipart.Writer, model string, input map[string]any, files map[string]string, maxCostEstimate string, dryRun bool) error {
	if err := mw.WriteField("model", model); err != nil {
		return err
	}
	if maxCostEstimate != "" {
		if err := mw.WriteField("max_cost_estimate", maxCostEstimate); err != nil {
			return err
		}
	}
	if dryRun {
		if err := mw.WriteField("dry_run", "true"); err != nil {
			return err
		}
	}
	for _, k := range sortedKeys(input) {
		if _, isFile := files[k]; isFile {
			continue
		}
		switch v := input[k].(type) {
		case []any:
			for _, x := range v {
				if err := mw.WriteField(k, schema.Format(x)); err != nil {
					return err
				}
			}
		default:
			if err := mw.WriteField(k, schema.Format(v)); err != nil {
				return err
			}
		}
	}
	for _, k := range sortedKeys(files) {
		path := files[k]
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		head := make([]byte, 512)
		n, _ := io.ReadFull(f, head)
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			_ = f.Close()
			return err
		}
		hdr := make(textproto.MIMEHeader)
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, k, api.SafeFilename(filepath.Base(path))))
		hdr.Set("Content-Type", api.DetectContentType(path, head[:n]))
		part, err := mw.CreatePart(hdr)
		if err != nil {
			_ = f.Close()
			return err
		}
		_, err = io.Copy(part, f)
		_ = f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
