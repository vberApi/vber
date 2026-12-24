package cmd

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.vber.ai/cli/internal/exitcode"
)

const meshTask = "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VM"

// meshResult is a finished 3D task: a model with its materials and textures, which refer to each
// other by name, its other format and a preview.
func meshResult(h *harness, query string) {
	cdn := func(p string) string { return h.api.srv.URL + "/cdn/" + p + query }
	file := func(kind, role, path, name string) map[string]any {
		e := map[string]any{"type": kind, "url": cdn(path), "format": strings.TrimPrefix(filepath.Ext(path), ".")}
		if role != "" {
			e["role"] = role
		}
		if name != "" {
			e["filename"] = name
		}
		e["content_type"], e["size"] = map[string]string{"3d": "model/" + e["format"].(string), "image": "image/png"}[kind], 4096
		return e
	}
	t := h.api.task(meshTask, "succeeded", 100)
	t["model"] = "mesh-1"
	t["output"] = map[string]any{
		"model_url":     cdn("1/chair.obj"),
		"model_urls":    map[string]any{"obj": cdn("1/chair.obj"), "glb": cdn("2/output.glb")},
		"thumbnail_url": cdn("5/output.png"),
		"outputs": []any{
			file("3d", "", "1/chair.obj", "chair.obj"), file("3d", "", "2/output.glb", ""),
			file("3d", "material", "3/chair.mtl", "chair.mtl"), file("image", "texture", "4/chair_color.png", "chair_color.png"),
			file("image", "preview", "5/output.png", ""),
		},
	}
	h.api.mu.Lock()
	h.api.fixed[meshTask] = t
	h.api.mu.Unlock()
}

func dirNames(t *testing.T, dir string) (out []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func fileFields(t *testing.T, v any, key string) (out []string) {
	t.Helper()
	list, _ := v.([]any)
	for _, f := range list {
		s, _ := f.(map[string]any)[key].(string)
		out = append(out, s)
	}
	return out
}

// Files that refer to each other keep their names, in a directory of the task's own; the list says
// what each one is.
func TestDownloadKeepsASetTogether(t *testing.T) {
	h := newHarness(t).loggedIn()
	meshResult(h, "")
	dir := t.TempDir()
	r := h.run("tasks", "download", meshTask, "-o", dir, "--json")
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	want := []string{"chair.mtl", "chair.obj", "chair_color.png", "model.glb", "preview.png"}
	if got := dirNames(t, filepath.Join(dir, meshTask)); !slices.Equal(got, want) {
		t.Fatalf("files %q", got)
	}
	files := mustJSON(t, r.stdout)["files"]
	if got := fileFields(t, files, "role"); !slices.Equal(got, []string{"", "", "material", "texture", "preview"}) {
		t.Fatalf("roles %q", got)
	}
	if got := fileFields(t, files, "format"); !slices.Equal(got, []string{"obj", "glb", "mtl", "png", "png"}) {
		t.Fatalf("formats %q", got)
	}
	if got := fileFields(t, files, "content_type"); got[2] != "model/mtl" || files.([]any)[2].(map[string]any)["size"] != float64(4096) {
		t.Fatalf("types %q: %v", got, files)
	}
	if list := h.run("tasks", "get", meshTask).stdout; !strings.Contains(list, "material · model/mtl · 4.1 KB") {
		t.Fatalf("task view:\n%s", list)
	}
	if got := fileFields(t, files, "path"); got[0] != filepath.Join(dir, meshTask, "chair.obj") {
		t.Fatalf("paths %q", got)
	}
}

// A complete OBJ set and a glTF with its .bin, with the names suppliers give (spaces, other letters, a
// .png that holds a JPEG), find each other in the folder they are saved to.
func TestDownloadedSetsOpenFromTheirFolder(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "sdks", "fixtures", "output_files.json"))
	if err != nil {
		t.Skip("the shared fixtures are not beside this copy of the CLI")
	}
	var doc struct {
		Cases []struct {
			Name       string
			Output     map[string]any
			Bodies     map[string]string
			References []struct{ In, Says, Finds string }
		}
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	sets := 0
	for _, c := range doc.Cases {
		if len(c.References) == 0 {
			continue
		}
		sets++
		h := newHarness(t).loggedIn()
		const cdn = "https://cdn.vber.ai/"
		h.api.cdn = func(w http.ResponseWriter, r *http.Request) bool {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte(c.Bodies[cdn+strings.TrimPrefix(r.URL.EscapedPath(), "/cdn/")]))
			return true
		}
		b, _ := json.Marshal(c.Output)
		var output map[string]any
		if err := json.Unmarshal([]byte(strings.ReplaceAll(string(b), cdn, h.api.srv.URL+"/cdn/")), &output); err != nil {
			t.Fatal(err)
		}
		task := h.api.task(meshTask, "succeeded", 100)
		task["output"] = output
		h.api.mu.Lock()
		h.api.fixed[meshTask] = task
		h.api.mu.Unlock()
		dir := t.TempDir()
		if r := h.run("tasks", "download", meshTask, "-o", dir); r.code != 0 {
			t.Fatalf("%s: %d %s", c.Name, r.code, r.stderr)
		}
		for _, ref := range c.References {
			body, err := os.ReadFile(filepath.Join(dir, meshTask, ref.In))
			_, missing := os.Stat(filepath.Join(dir, meshTask, ref.Finds))
			if err != nil || missing != nil || !strings.Contains(string(body), ref.Says) {
				t.Errorf("%s: %q does not find %q: %v %v", c.Name, ref.In, ref.Finds, err, missing)
			}
		}
	}
	if sets != 2 {
		t.Fatalf("%d sets", sets)
	}
}

// One failed file leaves the others, is named with a non-zero exit, and a rerun fetches only it.
func TestDownloadGoesOnAfterAFailedFile(t *testing.T) {
	h := newHarness(t).loggedIn()
	meshResult(h, "")
	var broken atomic.Bool
	broken.Store(true)
	h.api.cdn = func(w http.ResponseWriter, r *http.Request) bool {
		if broken.Load() && strings.HasSuffix(r.URL.Path, "chair.mtl") {
			w.WriteHeader(http.StatusNotFound)
			return true
		}
		return false
	}
	dir := t.TempDir()
	r := h.run("tasks", "download", meshTask, "-o", dir, "--json")
	v := mustJSON(t, r.stdout)
	if r.code != exitcode.Failure || len(v["files"].([]any)) != 4 || !slices.Equal(fileFields(t, v["failed"], "role"), []string{"material"}) {
		t.Fatalf("%d %s\n%s", r.code, r.stdout, r.stderr)
	}
	if msg := mustJSON(t, r.stderr)["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "1 of 5 files") || !strings.Contains(msg, "HTTP 404") {
		t.Fatalf("message %q", msg)
	}
	if n := h.api.countOf("GET", "/v1/tasks/"+meshTask); n != 2 {
		t.Fatalf("the task was read %d times: once for the result, once for new links", n)
	}
	text := h.run("tasks", "download", meshTask, "-o", dir)
	if text.code != exitcode.Failure || !strings.Contains(text.stderr, "run it again for what is missing") || !strings.Contains(text.stderr, "kept") {
		t.Fatalf("text: %d %s", text.code, text.stderr)
	}
	broken.Store(false)
	before := len(h.api.requests)
	r = h.run("tasks", "download", meshTask, "-o", dir, "--json")
	fetched := 0
	for _, req := range h.api.requests[before:] {
		if strings.HasPrefix(req.Path, "/cdn/") {
			fetched++
		}
	}
	if r.code != 0 || fetched != 1 || len(mustJSON(t, r.stdout)["files"].([]any)) != 5 {
		t.Fatalf("rerun: %d, %d files fetched\n%s", r.code, fetched, r.stdout)
	}
}

// A signed link that expired is replaced by reading the task again, and a partial file goes on
// under the new link.
func TestDownloadRenewsExpiredLinks(t *testing.T) {
	h := newHarness(t).loggedIn()
	meshResult(h, "?sig=old")
	h.api.cdn = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("sig") != "new" {
			meshResult(h, "?sig=new") // what the next read of the task answers
			w.WriteHeader(http.StatusForbidden)
			return true
		}
		return false
	}
	dir := t.TempDir()
	obj := filepath.Join(dir, meshTask, "chair.obj")
	if err := os.MkdirAll(filepath.Dir(obj), 0o750); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(obj+".part", []byte(strings.Repeat("v", 1000)), 0o600)
	_ = os.WriteFile(obj+".part.json", []byte(`{"validator":"\"e1\"","total":4096}`), 0o600)
	r := h.run("tasks", "download", meshTask, "-o", dir, "--json")
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	files := mustJSON(t, r.stdout)["files"].([]any)
	if len(files) != 5 || files[0].(map[string]any)["resumed"] != true || !strings.HasSuffix(files[4].(map[string]any)["url"].(string), "sig=new") {
		t.Fatalf("files %v", files)
	}
}

// -o with a file name takes the main result; what comes with it is saved beside it.
func TestRun3DToAFile(t *testing.T) {
	h := newHarness(t).loggedIn()
	id := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA"
	result := h.api.task(id, "succeeded", 100)
	url := h.api.srv.URL + "/cdn/"
	result["output"] = map[string]any{"model_url": url + "a/output.glb", "thumbnail_url": url + "b/output.png", "outputs": []any{
		map[string]any{"type": "3d", "url": url + "a/output.glb", "format": "glb", "filename": "chair.glb"},
		map[string]any{"type": "image", "url": url + "b/output.png", "role": "preview"},
	}}
	h.api.fixed[id] = result
	dir := t.TempDir()
	in := writeFile(t, dir, "in.obj", []byte("o chair\n"))
	r := h.run("run", "3d", "mesh-1", "--model-url", in, "-o", filepath.Join(dir, "out.glb"))
	if r.code != 0 || !slices.Equal(dirNames(t, dir), []string{"in.obj", "out-preview.png", "out.glb"}) {
		t.Fatalf("%d %q\n%s%s", r.code, dirNames(t, dir), r.stdout, r.stderr)
	}
	var fc map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/files").Body, &fc)
	if fc["content_type"] != "model/obj" {
		t.Fatalf("the upload declares %v", fc["content_type"])
	}
	if r := h.run("run", "video", "mesh-1"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "run 3d mesh-1") {
		t.Fatalf("a 3D model under run video: %d %s", r.code, r.stderr)
	}
}

// An unreachable file host is not tried again for every other file.
func TestDownloadStopsWhenTheHostIsUnreachable(t *testing.T) {
	h := newHarness(t).loggedIn()
	var tried atomic.Int32
	h.api.cdn = func(w http.ResponseWriter, _ *http.Request) bool {
		tried.Add(1)
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = c.Close()
		}
		return true
	}
	meshResult(h, "")
	start := time.Now()
	r := h.run("tasks", "download", meshTask, "-o", t.TempDir(), "--json")
	v := mustJSON(t, r.stdout)
	if r.code == 0 || len(v["failed"].([]any)) != 5 || time.Since(start) > 20*time.Second {
		t.Fatalf("%d after %s, %d requests: %s", r.code, time.Since(start), tried.Load(), r.stdout)
	}
}

func TestChatAttachesFiles(t *testing.T) {
	h := newHarness(t).loggedIn()
	pdf := writeFile(t, t.TempDir(), "r.pdf", []byte("%PDF-1.7\n"))
	id := "file_01JF8ZQ4W7X9Z1B3D5F7H9K1MN"
	r := h.run("run", "chat", "talk-1", "Compare", "--file", pdf, "--video", "https://e.test/v.mp4", "--image", "https://e.test/i.png", "--file", id, "--no-stream")
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	var body struct {
		Messages []struct {
			Content []map[string]any `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(h.api.last("POST", "/v1/chat/completions").Body, &body); err != nil {
		t.Fatal(err)
	}
	parts := body.Messages[0].Content
	var kinds []string
	for _, p := range parts {
		kinds = append(kinds, p["type"].(string))
	}
	if !slices.Equal(kinds, []string{"text", "file", "video_url", "image_url", "file"}) {
		t.Fatalf("parts %v", kinds)
	}
	if u, _ := parts[1]["file"].(map[string]any)["file_data"].(string); !strings.HasPrefix(u, "http") || parts[4]["file"].(map[string]any)["file_id"] != id {
		t.Fatalf("documents %v %v", parts[1], parts[4])
	}
	var fc map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/files").Body, &fc)
	if fc["content_type"] != "application/pdf" {
		t.Fatalf("the upload declares %v", fc["content_type"])
	}
}
