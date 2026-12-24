package vber_test

// Results of several files: what each file is, the names they are saved under, and saving them all.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	vber "go.vber.ai/sdk"
)

type outputCase struct {
	Name   string         `json:"name"`
	Output map[string]any `json:"output"`
	Files  []struct {
		URL      string  `json:"url"`
		Type     *string `json:"type"`
		Role     *string `json:"role"`
		Format   *string `json:"format"`
		Name     *string `json:"name"`
		Index    *int    `json:"index"`
		MIME     *string `json:"content_type"`
		Size     *int64  `json:"size"`
		Filename string  `json:"filename"`
	} `json:"files"`
	Bodies     map[string]string `json:"bodies"`
	References []struct {
		In    string `json:"in"`
		Says  string `json:"says"`
		Finds string `json:"finds"`
	} `json:"references"`
}

func outputCases(t *testing.T) []outputCase {
	t.Helper()
	b, err := os.ReadFile(sharedFile(t, "fixtures", "output_files.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []outputCase `json:"cases"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Cases
}

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func TestOutputFilesListsEveryFileOnceWithASafeName(t *testing.T) {
	for _, c := range outputCases(t) {
		task := &vber.Task{Output: c.Output}
		var want []vber.OutputFile
		var urls []string
		for _, f := range c.Files {
			var size int64
			if f.Size != nil {
				size = *f.Size
			}
			want = append(want, vber.OutputFile{ContentType: str(f.MIME), Size: size, URL: f.URL, Type: str(f.Type), Role: str(f.Role), Format: str(f.Format), Name: str(f.Name), Index: f.Index, Filename: f.Filename})
			urls = append(urls, f.URL)
		}
		got := task.OutputFiles()
		if !reflect.DeepEqual(got, want) || !slices.Equal(task.OutputURLs(), urls) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.Name, got, want)
		}
		names := map[string]bool{}
		for _, f := range got {
			if n := strings.ToLower(f.Filename); names[n] || n != filepath.Base(n) || strings.ContainsAny(n, `/\`) || strings.HasPrefix(n, ".") {
				t.Errorf("%s: name %q", c.Name, f.Filename)
			}
			names[strings.ToLower(f.Filename)] = true
		}
	}
}

// objSet is the OBJ set of the shared cases, its files served under base.
func objSet(t *testing.T, base, query string) *vber.Task {
	t.Helper()
	for _, c := range outputCases(t) {
		if strings.HasPrefix(c.Name, "an OBJ") {
			raw, _ := json.Marshal(c.Output)
			s := strings.ReplaceAll(string(raw), "https://cdn.vber.ai", base)
			for _, ext := range []string{".obj", ".mtl", ".png", ".zip"} {
				s = strings.ReplaceAll(s, "output"+ext+`"`, "output"+ext+query+`"`)
			}
			task := &vber.Task{ID: "task_1", Status: vber.TaskSucceeded}
			if err := json.Unmarshal([]byte(s), &task.Output); err != nil {
				t.Fatal(err)
			}
			if query != "" {
				task.Output["model_url"] = task.Output["model_url"].(string) + query
				for _, e := range task.Output["outputs"].([]any) {
					if m := e.(map[string]any); !strings.HasSuffix(m["url"].(string), query) {
						m["url"] = m["url"].(string) + query
					}
				}
			}
			return task
		}
	}
	t.Fatal("no OBJ case")
	return nil
}

var objNames = []string{"model.obj", "model.mtl", "model_base_color.png", "model_normal.png", "part-1.zip"}

func names(saved []vber.SavedFile) (out []string) {
	for _, s := range saved {
		out = append(out, filepath.Base(s.Path))
	}
	return out
}

func folderNames(t *testing.T, dir string) (out []string) {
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

func TestDownloadAllKeepsTheNamesOfASetAndSkipsWhatIsThere(t *testing.T) {
	needFixtures(t)
	cdn := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { _, _ = io.WriteString(w, r.URL.Path) })
	c := newClient(t, cdn, vber.WithHeader("X-Secret", "s"))
	task, dir := objSet(t, cdn.URL, ""), t.TempDir()
	saved, err := c.Tasks.DownloadAll(ctx, task, filepath.Join(dir, "out"))
	if err != nil || !slices.Equal(names(saved), objNames) || saved[0].Path != filepath.Join(dir, "out", "task_1", "model.obj") {
		t.Fatalf("%v %+v", err, saved)
	}
	if b, _ := os.ReadFile(saved[1].Path); string(b) != "/r7d/d2/model.mtl" || saved[1].Bytes != int64(len(b)) || saved[1].Skipped {
		t.Fatalf("%q %+v", b, saved[1])
	}
	for i := range 5 {
		if h := cdn.call(i).Header; h.Get("Authorization") != "" || h.Get("X-Secret") != "" {
			t.Fatalf("CDN got %v", h)
		}
	}
	again, err := c.Tasks.DownloadAll(ctx, task, filepath.Join(dir, "out"))
	if err != nil || cdn.count() != 5 || slices.ContainsFunc(again, func(s vber.SavedFile) bool { return !s.Skipped }) {
		t.Fatalf("again: %v %+v, %d requests", err, again, cdn.count())
	}
}

func TestASetOpensFromItsFolder(t *testing.T) {
	needFixtures(t)
	sets := 0
	for _, c := range outputCases(t) {
		if len(c.References) == 0 {
			continue
		}
		sets++
		types := map[string]string{}
		for _, f := range c.Files {
			types[f.URL] = str(f.MIME)
		}
		const cdn = "https://cdn.vber.ai"
		s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
			w.Header().Set("Content-Type", types[cdn+r.URL.EscapedPath()])
			_, _ = io.WriteString(w, c.Bodies[cdn+r.URL.EscapedPath()])
		})
		raw, _ := json.Marshal(c.Output)
		task := &vber.Task{ID: "task_1", Status: vber.TaskSucceeded}
		if err := json.Unmarshal([]byte(strings.ReplaceAll(string(raw), cdn, s.URL)), &task.Output); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		saved, err := newClient(t, s).Tasks.DownloadAll(ctx, task, dir)
		if err != nil || len(saved) != len(c.Files) {
			t.Fatalf("%s: %v %+v", c.Name, err, saved)
		}
		for _, f := range saved {
			if f.Bytes != f.File.Size {
				t.Errorf("%s: %d bytes, not %d", f.Path, f.Bytes, f.File.Size)
			}
		}
		for _, ref := range c.References {
			body, err := os.ReadFile(filepath.Join(dir, "task_1", ref.In))
			_, missing := os.Stat(filepath.Join(dir, "task_1", ref.Finds))
			if err != nil || missing != nil || !strings.Contains(string(body), ref.Says) {
				t.Errorf("%s: %q does not find %q: %v %v", c.Name, ref.In, ref.Finds, err, missing)
			}
		}
	}
	if sets != 2 {
		t.Fatalf("%d sets", sets)
	}
}

func TestDownloadAllReportsOneFailedFileAndFetchesOnlyItNext(t *testing.T) {
	needFixtures(t)
	broken := true
	var task *vber.Task
	reads := 0
	cdn := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/tasks/"):
			reads++
			writeJSON(w, 200, map[string]any{"id": "task_1", "status": "succeeded", "output": task.Output})
		case broken && (strings.HasSuffix(r.URL.Path, "model.mtl") || strings.HasSuffix(r.URL.Path, "normal.png")):
			w.WriteHeader(http.StatusNotFound)
		default:
			_, _ = io.WriteString(w, "x")
		}
	})
	task = objSet(t, cdn.URL, "")
	c, dir := newClient(t, cdn), t.TempDir()
	saved, err := c.Tasks.DownloadAll(ctx, task, dir)
	var de *vber.DownloadError
	if !errors.As(err, &de) || !errors.Is(err, vber.ErrNotFound) || de.TaskID != "task_1" || len(saved) != 3 || len(de.Failed) != 2 ||
		de.Failed[0].File.Filename != "model.mtl" || de.Failed[1].File.Filename != "model_normal.png" {
		t.Fatalf("%v %+v", err, saved)
	}
	if !strings.Contains(err.Error(), "2 of 5 files of task task_1") || !strings.Contains(err.Error(), "model.mtl: ") {
		t.Fatalf("message %q", err)
	}
	if reads != 1 {
		t.Fatalf("the links did not change, yet the task was read %d times", reads)
	}
	broken = false
	before := cdn.count()
	saved, err = c.Tasks.DownloadAll(ctx, task, dir)
	if err != nil || cdn.count() != before+2 || !saved[0].Skipped || saved[1].Skipped {
		t.Fatalf("second call: %v %+v, %d requests", err, saved, cdn.count()-before)
	}
}

func TestDownloadAllRenewsAnExpiredLink(t *testing.T) {
	needFixtures(t)
	var fresh *vber.Task
	cdn := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/tasks/"):
			writeJSON(w, 200, map[string]any{"id": "task_1", "status": "succeeded", "output": fresh.Output})
		case r.URL.Query().Get("sig") != "new":
			w.WriteHeader(http.StatusForbidden)
		}
	})
	fresh = objSet(t, cdn.URL, "?sig=new")
	saved, err := newClient(t, cdn).Tasks.DownloadAll(ctx, objSet(t, cdn.URL, "?sig=old"), t.TempDir())
	if err != nil || len(saved) != 5 || !strings.HasSuffix(saved[4].File.URL, "?sig=new") || cdn.count() != 1+1+5 {
		t.Fatalf("%v %+v, %d requests", err, saved, cdn.count())
	}
}

func TestDownloadAllNamesByContentTypeAndLeavesNoPartialFile(t *testing.T) {
	needFixtures(t)
	cdn := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) {
		if strings.HasSuffix(r.URL.Path, ".obj") { // cut off after 1 of 9 bytes
			w.Header().Set("Content-Length", "9")
		}
		w.Header().Set("Content-Type", "model/gltf-binary; x=1")
		_, _ = io.WriteString(w, "g")
	})
	c, dir := newClient(t, cdn), t.TempDir()
	bare := &vber.Task{ID: "task_2", Status: vber.TaskSucceeded, Output: map[string]any{"model_url": cdn.URL + "/a/output"}}
	saved, err := c.Tasks.DownloadAll(ctx, bare, dir)
	if err != nil || !slices.Equal(names(saved), []string{"model.glb"}) {
		t.Fatalf("%v %+v", err, saved)
	}
	if saved, err = c.Tasks.DownloadAll(ctx, bare, dir); err != nil || !saved[0].Skipped {
		t.Fatalf("again: %v %+v", err, saved)
	}
	_, err = c.Tasks.DownloadAll(ctx, objSet(t, cdn.URL, ""), dir)
	if !errors.Is(err, vber.ErrConnection) || !slices.Equal(folderNames(t, filepath.Join(dir, "task_1")), objNames[1:]) {
		t.Fatalf("%v %v", err, folderNames(t, filepath.Join(dir, "task_1")))
	}
}

func TestDownloadAllSaysWhenThereIsNothing(t *testing.T) {
	needFixtures(t)
	s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { w.WriteHeader(500) })
	c, dir := newClient(t, s), t.TempDir()
	set := objSet(t, s.URL, "").Output
	for want, task := range map[string]*vber.Task{
		"they have expired": {ID: "t", Status: vber.TaskSucceeded, OutputExpired: true},
		"no result files":   {ID: "t", Status: vber.TaskSucceeded, Output: map[string]any{"text": "{}"}},
		"only succeeded":    {ID: "t", Status: vber.TaskFailed, Output: set},
		"not a task ID":     {ID: "../../up", Status: vber.TaskSucceeded, Output: set},
	} {
		if _, err := c.Tasks.DownloadAll(ctx, task, dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if left := folderNames(t, dir); len(left) != 0 || s.count() != 0 {
		t.Errorf("left %v after %d requests", left, s.count())
	}
}

func TestWebhookTaskCarriesTheSameFiles(t *testing.T) {
	needFixtures(t)
	set := objSet(t, "https://cdn.vber.ai", "")
	body, _ := json.Marshal(map[string]any{"id": "evt_1", "object": "event", "type": "task.succeeded", "data": map[string]any{"id": "task_1", "output": set.Output}})
	event, err := vber.VerifyWebhook(body, vber.SignWebhook(body, "whsec_x", time.Now()), []string{"whsec_x"}, vber.VerifyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	task, err := event.Task()
	if err != nil || !reflect.DeepEqual(task.OutputFiles(), set.OutputFiles()) {
		t.Fatalf("%v %+v", err, task)
	}
}
