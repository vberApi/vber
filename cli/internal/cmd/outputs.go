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
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"go.vber.ai/cli/internal/api"
	"go.vber.ai/cli/internal/config"
	"go.vber.ai/cli/internal/ui"
)

// outputRef is one downloadable result file of a task or synchronous response.
type outputRef struct {
	Field  string `json:"field"`
	URL    string `json:"url"`
	Type   string `json:"type,omitempty"`   // image, video, audio, 3d
	Role   string `json:"role,omitempty"`   // what it is beside the result: texture, material, layer …
	Format string `json:"format,omitempty"` // glb, png …
	// ContentType is what the bytes are: a texture keeps the name its model refers to, whatever kind
	// of image it holds. Size is in bytes; 0 when the API does not say.
	ContentType string `json:"content_type,omitempty"`
	Size        int64  `json:"size,omitempty"`
	// Name is the file's name, unique in the result: "video.mp4", "layer-2.png". Kept: the API gave
	// it, because files of the result refer to each other by it (an OBJ, its MTL, the textures).
	Name string `json:"-"`
	Kept bool   `json:"-"`
	// Label says which one it is: of a texture base_color.
	Label string `json:"name,omitempty"`
}

// savedFile is a result written to disk.
type savedFile struct {
	outputRef
	URL     string `json:"url,omitempty"` // the link of outputRef, left out when there is none
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	Skipped bool   `json:"skipped,omitempty"`
	Resumed bool   `json:"resumed,omitempty"`
}

// failedFile is a result that could not be saved.
type failedFile struct {
	outputRef
	Error string `json:"error"`
	err   error
}

// saveFilesError says which files of a result could not be saved; the others are on disk.
type saveFilesError struct {
	failed []failedFile
	total  int
}

func (e *saveFilesError) Error() string {
	if e.total == 1 {
		return e.failed[0].Field + ": " + e.failed[0].Error
	}
	var shown []string
	for _, f := range e.failed[:min(3, len(e.failed))] {
		shown = append(shown, f.Field+": "+f.Error)
	}
	if more := len(e.failed) - len(shown); more > 0 {
		shown = append(shown, fmt.Sprintf("and %d more", more))
	}
	return fmt.Sprintf("%d of %d files: %s", len(e.failed), e.total, strings.Join(shown, "; "))
}

func (e *saveFilesError) Unwrap() error { return e.failed[0].err }

// fieldRank puts the main artefact first, then the list of every file, the stills (last frame,
// thumbnail) last.
func fieldRank(k string) int {
	switch k {
	case "model_url":
		return 0
	case "model_urls":
		return 1
	case "video_url":
		return 2
	case "video_urls":
		return 3
	case "image_url", "image_urls", "audio_url", "data", "url":
		return 10
	case "outputs":
		return 20
	}
	return 30
}

// collectOutputs lists the result files of a task output, each once, the main one first: "*_url"
// strings, "*_urls" arrays and maps, and lists of {url} entries. What a file is comes from its entry
// in "outputs", whichever member named it first.
func collectOutputs(output map[string]any) []outputRef {
	var refs []outputRef
	entries := map[string]map[string]any{}
	seen := map[string]bool{}
	add := func(field string, v any) {
		u, _ := v.(string)
		if isHTTP(u) && !seen[u] {
			seen[u] = true
			refs = append(refs, outputRef{Field: field, URL: u})
		}
	}
	keys := sortedKeys(output)
	sort.SliceStable(keys, func(i, j int) bool { return fieldRank(keys[i]) < fieldRank(keys[j]) })
	for _, k := range keys {
		switch v := output[k].(type) {
		case string:
			if strings.HasSuffix(k, "_url") || k == "url" {
				add(k, v)
			}
		case map[string]any: // model_urls: the formats of one model
			if strings.HasSuffix(k, "_urls") {
				for _, format := range sortedKeys(v) {
					add(k+"."+format, v[format])
				}
			}
		case []any:
			for i, x := range v {
				field := fmt.Sprintf("%s[%d]", k, i)
				if e, ok := x.(map[string]any); ok {
					add(field, e["url"])
					if u, _ := e["url"].(string); entries[u] == nil {
						entries[u] = e
					}
				} else if strings.HasSuffix(k, "_urls") {
					add(field, x)
				}
			}
		}
	}
	names := nameSet{}
	str := func(e map[string]any, k string) string { s, _ := e[k].(string); return s }
	// The names the API gives come first: the files that use them refer to each other.
	for i := range refs {
		if name := givenName(str(entries[refs[i].URL], "filename")); name != "" {
			refs[i].Name, refs[i].Kept = names.free(name), true
		}
	}
	for i := range refs {
		r := &refs[i]
		e := entries[r.URL]
		r.Label = str(e, "name")
		r.Type, r.Role, r.ContentType = str(e, "type"), str(e, "role"), str(e, "content_type")
		if n, ok := e["size"].(float64); ok && n > 0 {
			r.Size = int64(n)
		}
		ext := extFromURL(r.URL)
		if f := "." + strings.ToLower(str(e, "format")); extRe.MatchString(f) {
			ext = f
		} else if _, f, ok := strings.Cut(r.Field, "_urls."); ok && extRe.MatchString("."+f) {
			ext = "." + strings.ToLower(f)
		} else if ext == "" && r.ContentType != "" {
			ext = extFromType(r.ContentType)
		}
		r.Format = strings.TrimPrefix(ext, ".")
		if r.Kept {
			continue
		}
		var index *int
		if f, ok := e["index"].(float64); ok && f >= 0 {
			n := int(f)
			index = &n
		}
		stem := entryStem(r.Role, str(e, "name"), index)
		if stem == "" && strings.HasPrefix(r.Field, "outputs[") {
			kind := r.Type
			if kind == "3d" || kind == "" {
				kind = map[string]string{"3d": "model", "": "output"}[kind]
			}
			stem = entryStem(kind, str(e, "name"), index)
		}
		if stem == "" {
			stem = fileStem(r.Field)
		}
		r.Name = names.free(stem + ext)
	}
	return refs
}

// nameSet hands out file names that differ, also on a file system that ignores case.
type nameSet map[string]bool

func (s nameSet) free(name string) string {
	ext := filepath.Ext(name)
	out := name
	for n := 2; s[strings.ToLower(out)]; n++ {
		out = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, ext), n, ext)
	}
	s[strings.ToLower(out)] = true
	return out
}

var (
	unsafeNameRe = regexp.MustCompile(`[\p{Cc}\p{Cf}\x{FFFD}<>:"|?*]`)
	deviceNameRe = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)`)
	slugRe       = regexp.MustCompile(`[^A-Za-z0-9]+`)
)

// givenName makes a name the API gave one harmless file name: no folder, no hidden file, no device
// name. Everything else stays: other files of the result refer to this one by exactly this name.
func givenName(name string) string {
	r := []rune(unsafeNameRe.ReplaceAllString(name[strings.LastIndexAny(name, `/\`)+1:], "_"))
	name = strings.TrimRight(strings.TrimLeft(string(r[max(0, len(r)-240):]), ".- "), ". ")
	if deviceNameRe.MatchString(name) {
		return "_" + name
	}
	return name
}

// describe says what a result file is: "texture base_color · image/png · 1.2 MB".
func (r outputRef) describe() string {
	what := r.Role
	if r.Label != "" {
		what = strings.TrimSpace(what + " " + r.Label)
	}
	kind := r.Format
	if r.ContentType != "" {
		kind = r.ContentType
	}
	size := ""
	if r.Size > 0 {
		size = ui.Bytes(r.Size)
	}
	return strings.Join(slices.DeleteFunc([]string{what, kind, size}, func(s string) bool { return s == "" }), " "+ui.GlyphDot+" ")
}

// entryStem is the file-name part of a result that says what it is: its role, which one it is and its
// place ("texture-base-color", "layer-1" for index 0). "" without a role.
func entryStem(role, name string, index *int) string {
	slug := func(s string) string {
		s = slugRe.ReplaceAllString(s, "-")
		return strings.Trim(s[:min(60, len(s))], "-")
	}
	stem := slug(role)
	if stem == "" {
		return ""
	}
	if n := slug(name); n != "" {
		stem += "-" + n
	}
	if index != nil {
		stem += fmt.Sprintf("-%d", *index+1)
	}
	return stem
}

func isHTTP(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

var extRe = regexp.MustCompile(`^\.[A-Za-z0-9]{1,5}$`)

// fileStem turns a field into a file-name part: "video_url" → "video", "image_urls[1]" → "image-2",
// "model_urls.fbx" → "model".
func fileStem(field string) string {
	field, _, _ = strings.Cut(field, ".")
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
	if ext := api.ExtensionByType(mt); ext != "" {
		return ext
	}
	if exts, _ := mime.ExtensionsByType(mt); len(exts) > 0 && extRe.MatchString(exts[0]) {
		return exts[0]
	}
	return ""
}

// destination resolves --output: a directory (existing, or ending in a separator), or a file path.
func destination(out string) (dir, file string) {
	if out == "" {
		return ".", ""
	}
	out = expandHome(out)
	if st, err := os.Stat(out); err == nil && st.IsDir() {
		return out, ""
	}
	if strings.HasSuffix(out, "/") || strings.HasSuffix(out, string(filepath.Separator)) {
		return out, ""
	}
	return filepath.Dir(out), filepath.Base(out)
}

// resultName names file i of a result: after the task or request, or, when --output names a file,
// that file itself for the first and names beside it for the others ("chair.glb",
// "chair-preview.png").
func resultName(single, prefix, name string, i int) string {
	switch {
	case single == "":
		return api.SafeFilename(prefix + "-" + name)
	case i == 0:
		return single
	}
	return strings.TrimSuffix(single, filepath.Ext(single)) + "-" + name
}

// saveOutputs downloads result files with progress and resume. A file that fails does not stop the
// others: they are returned with a *saveFilesError. When a link no longer works, renew (nil: there is
// no way) reads the result again for a new one. Files that refer to each other by name keep their
// names, in a directory of their own named after prefix.
func (a *App) saveOutputs(ctx context.Context, refs []outputRef, out, prefix string, force bool, renew func() []outputRef) ([]savedFile, error) {
	dir, single := destination(out)
	kept := 0
	for _, r := range refs {
		if r.Kept {
			kept++
		}
	}
	if kept > 1 {
		dir, single = filepath.Join(dir, api.SafeFilename(prefix)), ""
	}
	var saved []savedFile
	var failed []failedFile
	refs = append([]outputRef{}, refs...)
	for i := range refs {
		name := refs[i].Name
		if kept <= 1 {
			name = resultName(single, prefix, name, i)
		}
		dest := filepath.Join(dir, name)
		res, err := a.saveOutput(ctx, refs[i], dest, name, force)
		if errors.Is(err, api.ErrGone) && renew != nil {
			// A signed link lives shorter than its file: the result read again has a new one.
			old := refs[i].URL
			for _, fresh := range renew() {
				for j := range refs {
					if refs[j].Field == fresh.Field {
						refs[j].URL = fresh.URL
					}
				}
			}
			if refs[i].URL == old {
				renew = nil
			} else {
				res, err = a.saveOutput(ctx, refs[i], dest, name, force)
			}
		}
		if ctx.Err() != nil && err != nil {
			return saved, ctx.Err()
		}
		if err != nil {
			if errors.Is(err, api.ErrGone) {
				api.DiscardPartial(dest)
			}
			failed = append(failed, failedFile{outputRef: refs[i], Error: err.Error(), err: err})
			var ne *api.NetworkError
			if errors.As(err, &ne) {
				// The file host cannot be reached: trying it for every other file only takes long.
				for _, r := range refs[i+1:] {
					failed = append(failed, failedFile{outputRef: r, Error: "not tried: " + err.Error(), err: err})
				}
				break
			}
			continue
		}
		if filepath.Ext(name) == "" && single == "" && !res.Skipped {
			if e := extFromType(res.ContentType); e != "" {
				if err := os.Rename(dest, dest+e); err == nil {
					res.Path = dest + e
				}
			}
		}
		saved = append(saved, savedFile{outputRef: refs[i], URL: refs[i].URL, Path: res.Path, Bytes: res.Bytes, Skipped: res.Skipped, Resumed: res.Resumed})
	}
	if len(failed) > 0 {
		return saved, &saveFilesError{failed: failed, total: len(refs)}
	}
	return saved, nil
}

func (a *App) saveOutput(ctx context.Context, r outputRef, dest, name string, force bool) (*api.DownloadResult, error) {
	live := a.live("Downloading " + name)
	defer live.Stop()
	return api.Download(ctx, a.transfer(), r.URL, dest, force, func(done, total int64) {
		if total > 0 {
			live.Progress(float64(done)/float64(total), ui.Bytes(done)+" / "+ui.Bytes(total))
		} else {
			live.Progress(-1, ui.Bytes(done))
		}
	})
}

// taskRenewer reads a task again for new links to its files.
func (a *App) taskRenewer(ctx context.Context, client *api.Client, id string) func() []outputRef {
	return func() []outputRef {
		t, _, err := client.GetTask(ctx, id)
		if err != nil {
			return nil
		}
		return collectOutputs(t.Output)
	}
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
	return savedFile{outputRef: outputRef{Field: "b64_json", Type: "image"}, Path: dest, Bytes: int64(len(data))}, nil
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
