package vber

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// OutputFile is one result file of a task (Task.OutputFiles). An empty string means that nothing
// says it.
type OutputFile struct {
	URL string
	// Type is image, video, audio or 3d.
	Type string
	// Role is what the file is beside the result (texture, material, layer, preview …); "" for the
	// result itself. New roles can appear.
	Role string
	// Format is the file extension without the dot (glb, png …).
	Format string
	// Name says which one: of a texture base_color, of an animation its name.
	Name string
	// Index is its place among files of its kind, from 0; nil when it has none.
	Index *int
	// ContentType is the MIME type of its bytes. It can differ from the extension: a texture keeps
	// the name its model refers to, whatever kind of image it holds.
	ContentType string
	// Size is its size in bytes; 0 when nothing says.
	Size int64
	// Filename is the name to save it under, unique within the task and safe on every system.
	// Files that refer to each other by name (an OBJ, its MTL, the textures) keep the names the
	// API gives them.
	Filename string
}

// SavedFile is a result file on disk (TasksService.DownloadAll).
type SavedFile struct {
	File  OutputFile
	Path  string
	Bytes int64
	// Skipped: it was there already, complete, from an earlier call; nothing was downloaded.
	Skipped bool
}

// FailedFile is a result file that could not be saved, and why.
type FailedFile struct {
	File OutputFile
	Err  error
}

// DownloadError reports the files DownloadAll could not save. The others are complete on disk: call
// it again to fetch only what is missing.
type DownloadError struct {
	TaskID string
	Saved  []SavedFile
	Failed []FailedFile
}

func (e *DownloadError) Error() string {
	var shown []string
	for _, f := range e.Failed[:min(3, len(e.Failed))] {
		shown = append(shown, f.File.Filename+": "+f.Err.Error())
	}
	if more := len(e.Failed) - len(shown); more > 0 {
		shown = append(shown, fmt.Sprintf("and %d more", more))
	}
	return fmt.Sprintf("vber: %d of %d files of task %s were not saved (%s); call again to fetch only what is missing",
		len(e.Failed), len(e.Saved)+len(e.Failed), e.TaskID, strings.Join(shown, "; "))
}

// Unwrap returns the error of every file.
func (e *DownloadError) Unwrap() []error {
	errs := make([]error, len(e.Failed))
	for i, f := range e.Failed {
		errs[i] = f.Err
	}
	return errs
}

var (
	mainMembers = []string{"model_url", "model_urls", "video_url", "video_urls"}
	stillRe     = regexp.MustCompile(`thumbnail|last_frame|preview|cover`)
	kindRes     = []struct {
		kind string
		re   *regexp.Regexp
	}{
		{"image", regexp.MustCompile(`thumbnail|frame|preview|cover|image`)},
		{"video", regexp.MustCompile(`video`)},
		{"audio", regexp.MustCompile(`audio`)},
		{"3d", regexp.MustCompile(`model`)},
	}
	extensionRe = regexp.MustCompile(`^[a-z0-9]{1,10}$`)
	unsafeRe    = regexp.MustCompile(`[\p{Cc}\p{Cf}\x{FFFD}<>:"|?*]`)
	reservedRe  = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])(\.|$)`)
	slugRe      = regexp.MustCompile(`[^A-Za-z0-9]+`)
	taskIDRe    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
)

// typeExtensions are the extensions of the content types a result file can have.
var typeExtensions = map[string]string{
	"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "image/gif": "gif", "image/avif": "avif", "image/svg+xml": "svg",
	"video/mp4": "mp4", "video/webm": "webm", "video/quicktime": "mov",
	"audio/mpeg": "mp3", "audio/wav": "wav", "audio/mp4": "m4a", "audio/ogg": "ogg", "audio/flac": "flac", "audio/aac": "aac",
	"model/gltf-binary": "glb", "model/gltf+json": "gltf", "model/fbx": "fbx", "model/obj": "obj", "model/mtl": "mtl", "model/stl": "stl",
	"model/vnd.usdz+zip": "usdz", "model/3mf": "3mf", "model/ply": "ply", "model/splat": "splat", "application/x-blender": "blend",
	"application/zip": "zip", "application/json": "json", "text/plain": "txt",
}

func isHTTP(s string) bool {
	s = strings.ToLower(s)
	return strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "http://")
}

func extensionOf(s string) string {
	if s = strings.ToLower(s); extensionRe.MatchString(s) {
		return s
	}
	return ""
}

// memberRank puts the main artefact first, then the list of every file, the stills last.
func memberRank(k string) int {
	switch i := slices.Index(mainMembers, k); {
	case i >= 0:
		return i
	case k == "outputs":
		return 20
	case stillRe.MatchString(k):
		return 30
	}
	return 10
}

// safeFilename makes a name the server gave one harmless file name: no folder, no hidden file, no
// device name. Everything else stays: other files of the result refer to this one by exactly this
// name.
func safeFilename(name string) string {
	r := []rune(unsafeRe.ReplaceAllString(name[strings.LastIndexAny(name, `/\`)+1:], "_"))
	name = strings.TrimRight(strings.TrimLeft(string(r[max(0, len(r)-240):]), ".- "), ". ")
	if reservedRe.MatchString(name) {
		return "_" + name
	}
	return name
}

func slug(s string) string {
	s = slugRe.ReplaceAllString(s, "-")
	return strings.Trim(s[:min(60, len(s))], "-")
}

// uniqueName is name, or the first free name-2.ext, name-3.ext …; names are compared as a file system
// that ignores case does.
func uniqueName(name string, taken map[string]bool) string {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	out := name
	for n := 2; taken[strings.ToLower(out)]; n++ {
		out = fmt.Sprintf("%s-%d%s", stem, n, ext)
	}
	taken[strings.ToLower(out)] = true
	return out
}

// OutputFiles lists every result file of the task output once, with what it is and the Filename to
// save it under: the main artefact first. Its links stop working at ExpiresAt at the latest; for an
// account whose links are signed, reading the task again gives fresh ones.
func (t *Task) OutputFiles() []OutputFile {
	listed := map[string]map[string]any{}
	entries, _ := t.Output["outputs"].([]any)
	for _, e := range entries {
		m, _ := e.(map[string]any)
		if u, _ := m["url"].(string); isHTTP(u) && listed[u] == nil {
			listed[u] = m
		}
	}
	formats := map[string]string{}
	byFormat, _ := t.Output["model_urls"].(map[string]any)
	for format, u := range byFormat {
		if s, ok := u.(string); ok {
			formats[s] = format
		}
	}

	var files []OutputFile
	var given []string // the names the API gives, by file
	seen := map[string]bool{}
	add := func(u, member string) {
		if seen[u] {
			return
		}
		seen[u] = true
		f, filename := OutputFile{URL: u}, ""
		if m := listed[u]; m != nil {
			f.Type, _ = m["type"].(string)
			f.Role, _ = m["role"].(string)
			f.Name, _ = m["name"].(string)
			f.Format, _ = m["format"].(string)
			filename, _ = m["filename"].(string)
			f.ContentType, _ = m["content_type"].(string)
			if n, ok := m["size"].(float64); ok && n >= 0 && n == float64(int64(n)) {
				f.Size = int64(n)
			}
			if n, ok := m["index"].(float64); ok && n >= 0 && n == float64(int(n)) {
				f.Index = Ptr(int(n))
			}
		} else {
			for _, k := range kindRes {
				if k.re.MatchString(member) {
					f.Type = k.kind
					break
				}
			}
			for _, role := range []string{"last_frame", "thumbnail"} {
				if f.Role == "" && strings.Contains(member, role) {
					f.Role = role
				}
			}
		}
		f.Format = cmp.Or(extensionOf(f.Format), extensionOf(formats[u]))
		if parsed, err := url.Parse(u); f.Format == "" && err == nil {
			f.Format = extensionOf(strings.TrimPrefix(path.Ext(parsed.Path), "."))
		}
		if f.Format == "" {
			f.Format = typeExtensions[strings.ToLower(f.ContentType)]
		}
		files, given = append(files, f), append(given, safeFilename(filename))
	}
	var walk func(v any, member string)
	walk = func(v any, member string) {
		switch x := v.(type) {
		case string:
			if isHTTP(x) {
				add(x, member)
			}
		case []any:
			for _, e := range x {
				walk(e, member)
			}
		case map[string]any:
			keys := slices.SortedFunc(maps.Keys(x), func(a, b string) int {
				return cmp.Or(cmp.Compare(memberRank(a), memberRank(b)), cmp.Compare(a, b))
			})
			for _, k := range keys {
				if k != "text" && k != "description" {
					walk(x[k], cmp.Or(member, k))
				}
			}
		}
	}
	walk(t.Output, "")

	taken := map[string]bool{}
	// The names the API gives come first: the files that use them refer to each other.
	for i := range files {
		if given[i] != "" {
			files[i].Filename = uniqueName(given[i], taken)
		}
	}
	for i := range files {
		f := &files[i]
		if f.Filename != "" {
			continue
		}
		stem := cmp.Or(f.Role, f.Type)
		if stem == "3d" {
			stem = "model"
		}
		name := cmp.Or(slug(stem), "file")
		if s := slug(f.Name); s != "" {
			name += "-" + s
		}
		if f.Index != nil {
			name += "-" + strconv.Itoa(*f.Index+1)
		}
		if f.Format != "" {
			name += "." + f.Format
		}
		f.Filename = uniqueName(name, taken)
	}
	return files
}

// OutputURLs lists the URL of every file of OutputFiles, in the same order.
func (t *Task) OutputURLs() []string {
	var out []string
	for _, f := range t.OutputFiles() {
		out = append(out, f.URL)
	}
	return out
}

// DownloadAll streams every result file of a succeeded task into dir/<task ID>/, under the names of
// OutputFiles. A file already there is kept, so a second call fetches only what is missing; a link
// that has expired is renewed. When a file could not be saved it returns the others with a
// *DownloadError.
func (s *TasksService) DownloadAll(ctx context.Context, t *Task, dir string, opts ...RequestOption) ([]SavedFile, error) {
	if t.Status != TaskSucceeded {
		return nil, fmt.Errorf("vber: task %s is %s; only succeeded tasks have results", t.ID, t.Status)
	}
	files := t.OutputFiles()
	if len(files) == 0 {
		if t.OutputExpired {
			return nil, fmt.Errorf("vber: task %s has no result files: they have expired", t.ID)
		}
		return nil, fmt.Errorf("vber: task %s has no result files", t.ID)
	}
	if !taskIDRe.MatchString(t.ID) {
		return nil, fmt.Errorf("vber: not a task ID: %q", t.ID)
	}
	folder := filepath.Join(dir, t.ID)
	if err := os.MkdirAll(folder, 0o777); err != nil {
		return nil, err
	}
	var saved []SavedFile
	var failed []FailedFile
	renewable := true
	for i := range files {
		done, err := s.saveFile(ctx, files[i], folder, opts)
		var api *APIError
		if errors.As(err, &api) && renewable && slices.Contains([]int{http.StatusForbidden, http.StatusNotFound, http.StatusGone}, api.Status) {
			// A signed link lives shorter than its file: reading the task again gives a new one.
			if current, gerr := s.Get(ctx, t.ID, opts...); gerr == nil {
				old := files[i].URL
				for _, fresh := range current.OutputFiles() {
					for j := range files {
						if files[j].Filename == fresh.Filename {
							files[j] = fresh
						}
					}
				}
				if renewable = files[i].URL != old; renewable {
					done, err = s.saveFile(ctx, files[i], folder, opts)
				}
			}
		}
		switch {
		case ctx.Err() != nil && err != nil:
			return saved, err
		case err != nil:
			failed = append(failed, FailedFile{File: files[i], Err: err})
		default:
			saved = append(saved, *done)
		}
	}
	if len(failed) > 0 {
		return saved, &DownloadError{TaskID: t.ID, Saved: saved, Failed: failed}
	}
	return saved, nil
}

func (s *TasksService) saveFile(ctx context.Context, f OutputFile, folder string, opts []RequestOption) (*SavedFile, error) {
	there := func(path string) *SavedFile {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			return &SavedFile{File: f, Path: path, Bytes: st.Size(), Skipped: true}
		}
		return nil
	}
	target := filepath.Join(folder, f.Filename)
	if done := there(target); done != nil {
		return done, nil
	}
	b, err := s.c.download(ctx, f.URL, opts)
	if err != nil {
		return nil, err
	}
	if f.Format == "" {
		mime, _, _ := strings.Cut(b.ContentType, ";")
		if ext := typeExtensions[strings.ToLower(strings.TrimSpace(mime))]; ext != "" {
			target += "." + ext
		}
		if done := there(target); done != nil {
			return done, b.Close()
		}
	}
	n, err := saveTo(b, target)
	if err != nil {
		return nil, err
	}
	return &SavedFile{File: f, Path: target, Bytes: n}, nil
}
