package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/schema"
	"go.vber.ai/cli/internal/ui"
)

// readInput parses --input: inline JSON, @file, or "-" for standard input.
func (a *App) readInput(spec string) (map[string]any, error) {
	if spec == "" {
		return map[string]any{}, nil
	}
	var raw []byte
	switch {
	case spec == "-":
		b, err := io.ReadAll(io.LimitReader(a.Stdin, 16<<20))
		if err != nil {
			return nil, err
		}
		raw = b
	case strings.HasPrefix(spec, "@"):
		b, err := os.ReadFile(strings.TrimPrefix(spec, "@"))
		if err != nil {
			return nil, usageErrf("--input: %v", err)
		}
		raw = b
	default:
		raw = []byte(spec)
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, usageHint("--input is not a JSON object: "+err.Error(), `example: --input '{"prompt":"a red fox","duration":5}'  or  --input @input.json`)
	}
	if v == nil {
		v = map[string]any{}
	}
	return v, nil
}

// parseParams applies repeated -p key=value pairs (values that parse as JSON are used as JSON).
func parseParams(dst map[string]any, pairs []string) error {
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return usageErrf("-p expects key=value, got %q", p)
		}
		dst[k] = schema.ParseLoose(v)
	}
	return nil
}

// parseMetadata reads repeated --metadata key=value pairs.
func parseMetadata(pairs []string) (map[string]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	md := map[string]string{}
	for _, p := range pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, usageErrf("--metadata expects key=value, got %q", p)
		}
		md[strings.TrimSpace(k)] = v
	}
	if len(md) > 16 {
		return nil, usageErr("--metadata holds at most 16 pairs")
	}
	return md, nil
}

// isRemoteRef reports whether a media value already references something the API can fetch.
func isRemoteRef(v string) bool {
	l := strings.ToLower(v)
	return strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "data:")
}

// fileIDRe is the form of a file ID (file_ + 22 to 36 letters and digits).
var fileIDRe = regexp.MustCompile(`^file_[0-9A-Za-z]{22,36}$`)

// isFileID reports whether a media value is the ID of an uploaded file (an input or a file of the
// asset library): every URL input accepts it in place of the file's URL. A local file of that very
// name wins (findLocalFiles); "./file_…" always names the local one.
func isFileID(v string) bool { return fileIDRe.MatchString(v) }

// localUploads finds media inputs that name local files.
type localFile struct {
	param string
	index int // -1 for a scalar
	path  string
}

func findLocalFiles(params []schema.Param, input map[string]any) ([]localFile, error) {
	var out []localFile
	check := func(param string, idx int, v any) error {
		s, ok := v.(string)
		if !ok || s == "" || isRemoteRef(s) {
			return nil
		}
		path := expandHome(s)
		st, err := os.Stat(path)
		if err != nil && isFileID(s) {
			return nil // a file of the account, referenced by its id: sent as it is
		}
		if err != nil {
			return usageErrf("--%s: %q is neither a URL, a file ID nor a readable file", schema.FlagName(param), s)
		}
		if st.IsDir() {
			return usageErrf("--%s: %s is a directory", schema.FlagName(param), s)
		}
		out = append(out, localFile{param: param, index: idx, path: path})
		return nil
	}
	for _, p := range params {
		if p.Upload == "" {
			continue
		}
		switch v := input[p.Name].(type) {
		case []any:
			for i, x := range v {
				if err := check(p.Name, i, x); err != nil {
					return nil, err
				}
			}
		case nil:
		default:
			if err := check(p.Name, -1, v); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~"+string(filepath.Separator)) || p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// uploadLocalFiles uploads every local media path through /v1/files and replaces it with the
// file's reference URL. Bytes this API key already uploaded, and that are still ready, are
// referenced again instead (uploads.go), so the same command builds the same request body.
func (a *App) uploadLocalFiles(ctx context.Context, client *api.Client, files []localFile, input map[string]any) error {
	scope := client.Scope()
	for _, f := range files {
		name := filepath.Base(f.path)
		lf, err := api.InspectFile(f.path)
		if err != nil {
			return usageErrf("--%s: %v", schema.FlagName(f.param), err)
		}
		key := uploadCacheKey(scope, lf)
		file, reused, err := a.cachedUpload(ctx, client, key, lf)
		if err != nil {
			return err
		}
		if reused {
			a.success("Using %s %s", name, a.errs().Dim(ui.Bytes(file.Size)+"  "+ui.GlyphDot+"  "+file.ID+"  "+ui.GlyphDot+"  uploaded earlier"))
		} else {
			live := a.live("Uploading " + name)
			res, err := client.Upload(ctx, a.transfer(), lf, func(done, total int64) {
				if total > 0 {
					live.Progress(float64(done)/float64(total), ui.Bytes(done)+" / "+ui.Bytes(total))
				}
				if total > 0 && done >= total {
					live.Set("Checking " + name)
				}
			})
			live.Stop()
			if err != nil {
				if errors.Is(err, api.ErrFileRejected) {
					return fmt.Errorf("%w (it is not a supported %s file)", err, f.param)
				}
				return err
			}
			file = res.File
			if exp := res.File.ExpiresAt; exp != nil {
				a.updateUploadCache(key, &uploadEntry{FileID: res.File.ID, URL: res.URL, ExpiresAt: *exp})
			}
			a.success("Uploaded %s %s", name, a.errs().Dim(ui.Bytes(res.File.Size)+"  "+ui.GlyphDot+"  "+res.File.ID))
		}
		url := *file.URL
		if f.index < 0 {
			input[f.param] = url
		} else if arr, ok := input[f.param].([]any); ok && f.index < len(arr) {
			arr[f.index] = url
		}
	}
	return nil
}

// missingRequired lists required properties absent from the input.
func missingRequired(params []schema.Param, input map[string]any) []string {
	var miss []string
	for _, p := range params {
		if _, ok := input[p.Name]; p.Required && !ok {
			miss = append(miss, "--"+p.Flag)
		}
	}
	sort.Strings(miss)
	return miss
}

// requestBody shapes the call for the model's endpoint: tasks wrap the input, the OpenAI-shaped
// endpoints take the input as the body itself.
func requestBody(m *api.ModelDetail, input map[string]any, webhookURL string, metadata map[string]string, maxCostEstimate string, dryRun bool) any {
	if m.Endpoint == "/v1/tasks" {
		return api.TaskCreate{Model: m.ID, Input: input, WebhookURL: webhookURL, Metadata: metadata, MaxCostEstimate: maxCostEstimate, DryRun: dryRun}
	}
	body := make(map[string]any, len(input)+3)
	for k, v := range input {
		body[k] = v
	}
	body["model"] = m.ID
	if maxCostEstimate != "" {
		body["max_cost_estimate"] = maxCostEstimate
	}
	if dryRun {
		body["dry_run"] = true
	}
	return body
}
