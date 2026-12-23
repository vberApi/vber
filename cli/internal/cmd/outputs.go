package cmd

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/config"
	"go.vber.ai/cli/internal/ui"
)

// outputRef is one downloadable result URL of a task or synchronous response.
type outputRef struct {
	Field string `json:"field"`
	URL   string `json:"url"`
	// Stem names the file after what it is ("base", "layer-2") when the result says so; else the
	// name comes from Field.
	Stem string `json:"-"`
}

// roleStem is the file-name part of a result that carries a role: the role, with its place when it
// has one ("layer-1" for index 0), and a number of its own if that name is taken. "" without a role.
func roleStem(role string, index *int, used map[string]bool) string {
	role = strings.ReplaceAll(strings.TrimSpace(role), "_", "-")
	if role == "" {
		return ""
	}
	stem := role
	if index != nil {
		stem = fmt.Sprintf("%s-%d", role, *index+1)
	}
	for n := 2; used[stem]; n++ {
		stem = fmt.Sprintf("%s-%d", role, n)
		if index != nil {
			stem = fmt.Sprintf("%s-%d-%d", role, *index+1, n)
		}
	}
	used[stem] = true
	return stem
}

// savedFile is a result written to disk.
type savedFile struct {
	Field   string `json:"field"`
	URL     string `json:"url,omitempty"`
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	Skipped bool   `json:"skipped,omitempty"`
	Resumed bool   `json:"resumed,omitempty"`
}

var primaryFields = map[string]int{"video_url": 0, "image_url": 0, "image_urls": 0, "audio_url": 0, "data": 0, "url": 0}

// collectOutputs walks a task output for result URLs: "*_url" strings, "*_urls" arrays and
// "data": [{url}] (the image shape), primary results first.
func collectOutputs(output map[string]any) []outputRef {
	var refs []outputRef
	stems := map[string]bool{}
	keys := make([]string, 0, len(output))
	for k := range output {
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		pi, iok := primaryFields[keys[i]]
		pj, jok := primaryFields[keys[j]]
		if iok != jok {
			return iok
		}
		if pi != pj {
			return pi < pj
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		switch v := output[k].(type) {
		case string:
			if (strings.HasSuffix(k, "_url") || k == "url") && isHTTP(v) {
				refs = append(refs, outputRef{Field: k, URL: v})
			}
		case []any:
			for i, x := range v {
				switch e := x.(type) {
				case string:
					if strings.HasSuffix(k, "_urls") && isHTTP(e) {
						refs = append(refs, outputRef{Field: fmt.Sprintf("%s[%d]", k, i), URL: e})
					}
				case map[string]any:
					if u, ok := e["url"].(string); ok && isHTTP(u) {
						role, _ := e["role"].(string)
						var index *int
						if f, ok := e["index"].(float64); ok && f >= 0 {
							n := int(f)
							index = &n
						}
						refs = append(refs, outputRef{Field: fmt.Sprintf("%s[%d]", k, i), URL: u, Stem: roleStem(role, index, stems)})
					}
				}
			}
		}
	}
	// One file can have two names (thumbnail_url and last_frame_url): the first in this order counts.
	// What a file is comes from `outputs`, which lists it again: the name it has there is kept.
	first := map[string]int{}
	kept := refs[:0]
	for _, r := range refs {
		if i, dup := first[r.URL]; dup {
			if kept[i].Stem == "" {
				kept[i].Stem = r.Stem
			}
			continue
		}
		first[r.URL] = len(kept)
		kept = append(kept, r)
	}
	return kept
}

func isHTTP(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

var extRe = regexp.MustCompile(`^\.[A-Za-z0-9]{1,5}$`)

// fileStem turns a field into a file-name part: "video_url" → "video", "image_urls[1]" → "image-2".
func fileStem(field string) string {
	base, idx, hasIdx := strings.Cut(field, "[")
	base = strings.TrimSuffix(strings.TrimSuffix(base, "_urls"), "_url")
	if base == "data" && hasIdx {
		var n int
		_, _ = fmt.Sscanf(strings.TrimSuffix(idx, "]"), "%d", &n)
		return fmt.Sprintf("%d", n+1)
	}
	if base == "data" || base == "url" {
		base = "output"
	}
	base = strings.ReplaceAll(base, "_", "-")
	if hasIdx {
		var n int
		_, _ = fmt.Sscanf(strings.TrimSuffix(idx, "]"), "%d", &n)
		return fmt.Sprintf("%s-%d", base, n+1)
	}
	return base
}

func extFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if ext := strings.ToLower(path.Ext(u.Path)); extRe.MatchString(ext) {
		return ext
	}
	return ""
}

func extFromType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return ""
	}
	switch mt {
	case "image/jpeg":
		return ".jpg"
	case "video/mp4":
		return ".mp4"
	case "audio/mpeg":
		return ".mp3"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	}
	if exts, _ := mime.ExtensionsByType(mt); len(exts) > 0 && extRe.MatchString(exts[0]) {
		return exts[0]
	}
	return ""
}

// destination resolves --output for n files: a directory (existing, or ending in a separator, or
// several files), or a single file path.
func destination(out string, n int) (dir, file string) {
	if out == "" {
		return ".", ""
	}
	out = expandHome(out)
	if st, err := os.Stat(out); err == nil && st.IsDir() {
		return out, ""
	}
	if strings.HasSuffix(out, "/") || strings.HasSuffix(out, string(filepath.Separator)) || n > 1 {
		return out, ""
	}
	return filepath.Dir(out), filepath.Base(out)
}

// saveOutputs downloads result URLs with progress and resume.
func (a *App) saveOutputs(ctx context.Context, refs []outputRef, out, prefix string, force bool) ([]savedFile, error) {
	dir, single := destination(out, len(refs))
	var saved []savedFile
	hc := a.transfer()
	for _, r := range refs {
		ext := extFromURL(r.URL)
		name := single
		if name == "" {
			stem := r.Stem
			if stem == "" {
				stem = fileStem(r.Field)
			}
			name = api.SafeFilename(prefix + "-" + stem + ext)
		}
		dest := filepath.Join(dir, name)
		live := a.live("Downloading " + name)
		res, err := api.Download(ctx, hc, r.URL, dest, force, func(done, total int64) {
			if total > 0 {
				live.Progress(float64(done)/float64(total), ui.Bytes(done)+" / "+ui.Bytes(total))
			} else {
				live.Progress(-1, ui.Bytes(done))
			}
		})
		live.Stop()
		if err != nil {
			return saved, fmt.Errorf("%s: %w", r.Field, err)
		}
		if ext == "" && single == "" && !res.Skipped {
			if e := extFromType(res.ContentType); e != "" {
				renamed := dest + e
				if err := os.Rename(dest, renamed); err == nil {
					res.Path = renamed
				}
			}
		}
		sf := savedFile{Field: r.Field, URL: r.URL, Path: res.Path, Bytes: res.Bytes, Skipped: res.Skipped, Resumed: res.Resumed}
		saved = append(saved, sf)
	}
	return saved, nil
}

// saveBase64 writes an inline (b64_json) result. Without replace an existing file is kept and the
// image goes to a free name beside it: inline bytes cannot be downloaded again. With sniff (a name the
// CLI made up) the extension follows the bytes, which may not be in the format the name assumed.
func saveBase64(b64, dir, name string, replace, sniff bool) (savedFile, error) {
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return savedFile{}, fmt.Errorf("decoding the image: %w", err)
	}
	if ct := http.DetectContentType(data); sniff && strings.HasPrefix(ct, "image/") {
		if ext := extFromType(ct); ext != "" {
			name = strings.TrimSuffix(name, filepath.Ext(name)) + ext
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return savedFile{}, err
	}
	dest := filepath.Join(dir, name)
	if !replace {
		dest = freePath(dest)
	}
	if err := config.WriteFileAtomic(dest, data, 0o644); err != nil {
		return savedFile{}, err
	}
	return savedFile{Field: "b64_json", Path: dest, Bytes: int64(len(data))}, nil
}

// freePath is p when nothing exists there, else the first free "name-2.ext", "name-3.ext" … beside
// it. Paid bytes that only exist in memory (speech, inline images, transcripts) go there instead of
// being dropped because a file of the same name exists.
func freePath(p string) string {
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		return p
	}
	ext := filepath.Ext(p)
	stem := strings.TrimSuffix(p, ext)
	for i := 2; i < 10_000; i++ {
		c := fmt.Sprintf("%s-%d%s", stem, i, ext)
		if _, err := os.Lstat(c); errors.Is(err, fs.ErrNotExist) {
			return c
		}
	}
	return fmt.Sprintf("%s-%d%s", stem, time.Now().UnixNano(), ext)
}

// checkOutput refuses, before anything is paid for, an --output that cannot take the result: an
// existing file without --force (it would be kept, or the paid result dropped), or a path under
// something that is not a directory. A directory, or a new path under one, passes.
func checkOutput(out string, force bool) error {
	if out == "" {
		return nil
	}
	p := expandHome(out)
	st, err := os.Stat(p)
	switch {
	case err == nil && st.IsDir():
		return nil
	case err == nil && !force:
		return usageHint(out+" already exists; nothing was run", "use --force to replace it, or choose another -o")
	case err == nil:
		return nil
	case !missing(err):
		return usageErrf("-o %s: %v", out, err)
	}
	// A new path: the nearest part of it that exists must be a directory.
	for dir := filepath.Dir(filepath.Clean(p)); ; dir = filepath.Dir(dir) {
		st, err := os.Stat(dir)
		if err == nil {
			if !st.IsDir() {
				return usageHint(fmt.Sprintf("-o %s: %s is not a directory; nothing was run", out, displayPath(dir)), "choose another -o")
			}
			return nil
		}
		if !missing(err) {
			return usageErrf("-o %s: %v", out, err)
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}

// missing reports a stat error meaning "nothing there": not found, or a file where the path
// expects a directory (then the walk up finds that file).
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// reportSaved names the files a command wrote, on stderr. With --json too: the API object on stdout
// does not hold them. A command that fails afterwards does not call it then, so that the error is
// alone on stderr.
func (a *App) reportSaved(files []savedFile) {
	if a.opts.quiet {
		return
	}
	st := a.errs()
	for _, f := range files {
		switch {
		case f.Skipped:
			fmt.Fprintf(a.Stderr, "  %s %s %s\n", st.Dim("kept "), displayPath(f.Path), st.Dim("(already exists; --force to replace)"))
		default:
			extra := ui.Bytes(f.Bytes)
			if f.Resumed {
				extra += ", resumed"
			}
			fmt.Fprintf(a.Stderr, "  %s Saved %s %s\n", st.Success(ui.GlyphOK), st.Bold(displayPath(f.Path)), st.Dim(extra))
		}
	}
}

func displayPath(p string) string {
	if filepath.IsAbs(p) {
		if wd, err := os.Getwd(); err == nil {
			if rel, err := filepath.Rel(wd, p); err == nil && !strings.HasPrefix(rel, "..") {
				p = rel
			}
		}
	}
	if !filepath.IsAbs(p) && !strings.HasPrefix(p, ".") {
		p = "." + string(filepath.Separator) + p
	}
	return p
}
