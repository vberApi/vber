package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.vber.ai/cli/internal/exitcode"
)

func TestFilesUploadListAndDeduplicate(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	fox := writeFile(t, dir, "fox.png", []byte("\x89PNG fox"))
	clip := writeFile(t, dir, "run.mp4", bytes.Repeat([]byte("m"), 2000))

	up := h.run("files", "upload", fox, clip, "--folder", "/characters/fox/", "--tag", "reference", "--tag", "approved")
	if up.code != 0 || !strings.Contains(up.stderr, "Uploaded fox.png") || !strings.Contains(up.stderr, "Uploaded run.mp4") {
		t.Fatalf("upload: %d %s", up.code, up.stderr)
	}
	// Piped, the IDs are the output: one per line.
	if up.stdout != "file_1\nfile_2\n" {
		t.Fatalf("upload stdout %q", up.stdout)
	}
	if string(h.api.files["file_1"]) != "\x89PNG fox" {
		t.Fatal("the bytes were not uploaded")
	}
	var fc map[string]any
	_ = json.Unmarshal(h.api.requests[0].Body, &fc)
	if fc["purpose"] != "library" || fc["folder"] != "characters/fox" || len(fc["tags"].([]any)) != 2 ||
		!regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(fc["sha256"].(string)) || fc["content_type"] != "image/png" {
		t.Fatalf("file create %v", fc)
	}

	// The same bytes again: nothing is sent, the file that holds them is named.
	puts := h.api.countOf("PUT", "/upload/file_1")
	again := writeFile(t, dir, "copy-of-fox.png", []byte("\x89PNG fox"))
	if dup := h.run("files", "upload", again); dup.code != 0 || !strings.Contains(dup.stderr, "copy-of-fox.png is already in the library") {
		t.Fatalf("duplicate: %d %s", dup.code, dup.stderr)
	}
	dup := h.run("files", "upload", again, "--json")
	if dup.code != 0 || dup.stderr != "" {
		t.Fatalf("duplicate with --json: %d %q", dup.code, dup.stderr)
	}
	one := mustJSON(t, dup.stdout)["files"].([]any)[0].(map[string]any)
	if one["existing"] != true || one["file"].(map[string]any)["id"] != "file_1" || one["file"].(map[string]any)["filename"] != "fox.png" {
		t.Fatalf("duplicate json %s", dup.stdout)
	}
	if h.api.countOf("PUT", "/upload/file_1") != puts || h.api.fileSeq != 2 {
		t.Fatal("a duplicate was uploaded again")
	}

	ls := h.run("files", "ls")
	for _, want := range []string{"FILE", "NAME", "TYPE", "SIZE", "FOLDER", "CREATED", "file_1", "fox.png", "image/png", "8 B", "characters/fox", "run.mp4", "2.0 KB"} {
		if !strings.Contains(ls.stdout, want) {
			t.Errorf("ls missing %q:\n%s", want, ls.stdout)
		}
	}
	if strings.Index(ls.stdout, "run.mp4") > strings.Index(ls.stdout, "fox.png") {
		t.Errorf("ls is not newest first:\n%s", ls.stdout)
	}
	f := h.run("files", "ls", "--folder", "characters", "--recursive", "--type", "image", "--tag", "reference", "--query", "FOX", "--limit", "5", "--json")
	list := mustJSON(t, f.stdout)
	if f.code != 0 || len(list["data"].([]any)) != 1 || list["data"].([]any)[0].(map[string]any)["expires_at"] != nil {
		t.Fatalf("filtered ls: %d %s", f.code, f.stdout)
	}
	top := h.run("files", "ls", "--folder", "")
	if top.code != 0 || !strings.Contains(top.stderr, "No files match") {
		t.Fatalf("top level: %d %s %s", top.code, top.stdout, top.stderr)
	}
	// --limit pages; --all follows them.
	page := mustJSON(t, h.run("files", "ls", "--limit", "1", "--json").stdout)
	if len(page["data"].([]any)) != 1 || page["next_cursor"] != "1" {
		t.Fatalf("page %v", page)
	}
	all := mustJSON(t, h.run("files", "ls", "--limit", "1", "--all", "--json").stdout)
	if len(all["data"].([]any)) != 2 || all["next_cursor"] != nil {
		t.Fatalf("all %v", all)
	}
	for _, bad := range [][]string{{"files", "ls", "--type", "text"}, {"files", "ls", "--limit", "0"}, {"files", "ls", "--recursive"}, {"files", "upload"},
		{"files", "upload", filepath.Join(dir, "missing.png")}} {
		if r := h.run(bad...); r.code != exitcode.Usage {
			t.Errorf("%v: exit %d", bad, r.code)
		}
	}
}

func TestFilesEmptyAndFullLibrary(t *testing.T) {
	h := newHarness(t).loggedIn()
	if r := h.run("files", "ls"); r.code != 0 || !strings.Contains(r.stderr, "The asset library is empty") {
		t.Fatalf("empty: %d %s", r.code, r.stderr)
	}
	h.api.libraryFull = true
	p := writeFile(t, t.TempDir(), "big.png", []byte("\x89PNG"))
	r := h.run("files", "upload", p)
	if r.code != exitcode.InvalidRequest || !strings.Contains(r.stderr, "no room") || !strings.Contains(r.stderr, "vber files usage") {
		t.Fatalf("full: %d %s", r.code, r.stderr)
	}
}

func TestFilesEnable(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.api.libraryClosed, h.api.libraryMinPaid, h.api.libraryPaid = true, "10", "2.5"
	p := writeFile(t, t.TempDir(), "fox.png", []byte("\x89PNG fox"))

	// A library that is not open takes nothing: the server's words, and where to open it.
	up := h.run("files", "upload", p)
	if up.code != exitcode.InvalidRequest || !strings.Contains(up.stderr, "not open for this account") || !strings.Contains(up.stderr, "vber files enable") ||
		h.api.countOf("PUT", "/upload/file_1") != 0 {
		t.Fatalf("upload closed: %d %s", up.code, up.stderr)
	}
	uj := mustJSON(t, h.run("files", "upload", p, "--json").stderr)["error"].(map[string]any)
	if uj["param"] != "purpose" || !strings.Contains(fmt.Sprint(uj["hint"]), "vber files enable") {
		t.Fatalf("upload closed json %v", uj)
	}

	// Not paid enough: usage says what it takes, enable is refused and nothing changes.
	u := h.run("files", "usage")
	for _, want := range []string{"not open", "$10.0000 in total", "$2.5000 so far", "top up", "vber files enable"} {
		if !strings.Contains(u.stdout, want) {
			t.Errorf("usage (not eligible) missing %q:\n%s", want, u.stdout)
		}
	}
	if v := mustJSON(t, h.run("files", "usage", "--json").stdout); v["enabled"] != false || v["enabled_at"] != nil || v["eligible"] != false ||
		v["min_paid"] != "10.0000" || v["paid"] != "2.5000" {
		t.Fatalf("usage json %v", v)
	}
	no := h.run("files", "enable")
	if no.code != exitcode.InvalidRequest || !strings.Contains(no.stderr, "paid $10.0000 in total") || !strings.Contains(no.stderr, "top up") || !h.api.libraryClosed {
		t.Fatalf("enable refused: %d %s", no.code, no.stderr)
	}
	nj := mustJSON(t, h.run("files", "enable", "--json").stderr)["error"].(map[string]any)
	if nj["code"] != "invalid_parameter" || !strings.Contains(fmt.Sprint(nj["hint"]), "top up") {
		t.Fatalf("enable refused json %v", nj)
	}

	// Paid enough: usage points at the command, enable opens the library, uploads go through.
	h.api.libraryPaid = "25"
	u = h.run("files", "usage")
	if !strings.Contains(u.stdout, "not open") || !strings.Contains(u.stdout, "open it: vber files enable") || strings.Contains(u.stdout, "in total") {
		t.Fatalf("usage (eligible):\n%s", u.stdout)
	}
	yes := h.run("files", "enable")
	if yes.code != 0 || !strings.Contains(yes.stderr, "The asset library is open") || h.api.libraryClosed {
		t.Fatalf("enable: %d %s", yes.code, yes.stderr)
	}
	if got := h.api.last("POST", "/v1/files/enable"); len(got.Body) != 0 {
		t.Fatalf("enable sent a body: %s", got.Body)
	}
	// Opening an open library changes nothing; --json passes the answer through.
	again := mustJSON(t, h.run("files", "enable", "--json").stdout)
	if again["object"] != "file.usage" || again["enabled"] != true || again["enabled_at"] != float64(1797000000) || again["paid"] != "25.0000" {
		t.Fatalf("enable json %v", again)
	}
	if u = h.run("files", "usage"); strings.Contains(u.stdout, "not open") || !strings.Contains(u.stdout, "open") || strings.Contains(u.stdout, "files enable") {
		t.Fatalf("usage (open):\n%s", u.stdout)
	}
	if r := h.run("files", "upload", p); r.code != 0 {
		t.Fatalf("upload open: %d %s", r.code, r.stderr)
	}
	if r := h.run("files", "enable", "now"); r.code != exitcode.Usage {
		t.Fatalf("enable with an argument: exit %d", r.code)
	}
}

func TestFilesMoveGetUsageRemove(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	if r := h.run("files", "upload", writeFile(t, dir, "fox.png", []byte("\x89PNG fox")), "--folder", "characters", "--tag", "draft"); r.code != 0 {
		t.Fatalf("upload: %d %s", r.code, r.stderr)
	}
	if r := h.run("files", "upload", writeFile(t, dir, "hum.wav", bytes.Repeat([]byte("a"), 300))); r.code != 0 {
		t.Fatalf("upload: %d %s", r.code, r.stderr)
	}

	mv := h.run("files", "mv", "file_1", "--name", "fox-front.png", "--folder", "characters/approved", "--tag", "reference")
	if mv.code != 0 || !strings.Contains(mv.stderr, "Updated file_1 fox-front.png") || !strings.Contains(mv.stderr, "characters/approved") {
		t.Fatalf("mv: %d %s", mv.code, mv.stderr)
	}
	if got := string(h.api.last("PATCH", "/v1/files/file_1").Body); got != `{"filename":"fox-front.png","folder":"characters/approved","tags":["reference"]}` {
		t.Fatalf("mv body %s", got)
	}
	// Only what was asked for is sent; "" moves to the top level and clears the tags.
	if r := h.run("files", "mv", "file_1", "--folder", "", "--tag", "", "--json"); r.code != 0 || mustJSON(t, r.stdout)["folder"] != "" {
		t.Fatalf("mv top: %d %s", r.code, r.stdout)
	}
	if got := string(h.api.last("PATCH", "/v1/files/file_1").Body); got != `{"folder":"","tags":[]}` {
		t.Fatalf("mv top body %s", got)
	}
	if r := h.run("files", "mv", "file_1"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "--name, --folder or --tag") {
		t.Fatalf("mv nothing: %d %s", r.code, r.stderr)
	}
	if r := h.run("files", "mv", "file_9", "--name", "x.png"); r.code != exitcode.NotFound {
		t.Fatalf("mv unknown: %d", r.code)
	}

	// The download follows the API's redirect itself, and the key stays with the API.
	out := filepath.Join(t.TempDir(), "refs") + string(filepath.Separator)
	g := h.run("files", "get", "file_1", "-o", out)
	if g.code != 0 || !strings.Contains(g.stderr, "Saved") {
		t.Fatalf("get: %d %s", g.code, g.stderr)
	}
	if st, err := os.Stat(filepath.Join(out, "fox-front.png")); err != nil || st.Size() != 4096 {
		t.Fatalf("downloaded file: %v", err)
	}
	if h.api.last("GET", "/v1/files/file_1/content").Header.Get("Authorization") == "" {
		t.Fatal("the content request went out without the key")
	}
	if h.api.last("GET", "/cdn/library/file_1").Header.Get("Authorization") != "" {
		t.Fatal("the key reached the storage link")
	}
	kept := h.run("files", "get", "file_1", "-o", out, "--json")
	saved := mustJSON(t, kept.stdout)
	if kept.code != 0 || saved["file"] != "file_1" || saved["files"].([]any)[0].(map[string]any)["skipped"] != true || strings.Contains(kept.stdout, "/cdn/") {
		t.Fatalf("get again: %d %s", kept.code, kept.stdout)
	}
	if r := h.run("files", "get", "file_9"); r.code != exitcode.NotFound {
		t.Fatalf("get unknown: %d", r.code)
	}

	u := h.run("files", "usage")
	for _, want := range []string{"Asset library", "2 files", "308 B", "of 1.0 KB", "31%", "(top level)", "FOLDER"} {
		if !strings.Contains(u.stdout, want) {
			t.Errorf("usage missing %q:\n%s", want, u.stdout)
		}
	}
	if v := mustJSON(t, h.run("files", "usage", "--json").stdout); v["object"] != "file.usage" || v["bytes_limit"] != float64(1000) {
		t.Fatalf("usage json %v", v)
	}

	// Deleting cannot be undone: where nobody can answer, it needs --yes.
	if r := h.run("files", "rm", "file_1"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "--yes") || h.api.countOf("DELETE", "/v1/files/file_1") != 0 {
		t.Fatalf("rm unasked: %d %s", r.code, r.stderr)
	}
	h.tty, h.stdinTTY = true, true
	h.stdin = "\n" // Enter is no
	no := h.run("files", "rm", "file_1", "file_2")
	if no.code != exitcode.Interrupted || !strings.Contains(no.stderr, "Delete these 2 files?") || !strings.Contains(no.stderr, "[y/N]") ||
		!strings.Contains(no.stderr, "fox-front.png") || !strings.Contains(no.stderr, "othing was deleted") || len(h.api.library) != 2 {
		t.Fatalf("rm declined: %d %s", no.code, no.stderr)
	}
	h.stdin = "y\n"
	if r := h.run("files", "rm", "file_9"); r.code != exitcode.NotFound {
		t.Fatalf("rm unknown: %d %s", r.code, r.stderr)
	}
	yes := h.run("files", "rm", "file_1")
	if yes.code != 0 || !strings.Contains(yes.stderr, "Deleted file_1") || len(h.api.library) != 1 {
		t.Fatalf("rm confirmed: %d %s", yes.code, yes.stderr)
	}
	h.tty, h.stdinTTY, h.stdin = false, false, ""
	j := h.run("files", "rm", "file_2", "--yes", "--json")
	d := mustJSON(t, j.stdout)["data"].([]any)
	if j.code != 0 || len(d) != 1 || d[0].(map[string]any)["deleted"] != true || len(h.api.library) != 0 {
		t.Fatalf("rm json: %d %s", j.code, j.stdout)
	}
}

func TestRunAndQuotePassFileIDsThrough(t *testing.T) {
	h := newHarness(t).loggedIn()
	const id = "file_01JF8ZQ4W7X9Z1B3D5F7H9K1MN"
	r := h.run("run", "upscale", "img-up", "--image-url", id, "--scale", "2", "--no-wait")
	if r.code != 0 {
		t.Fatalf("run: %d %s", r.code, r.stderr)
	}
	var body map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/tasks").Body, &body)
	if body["input"].(map[string]any)["image_url"] != id {
		t.Fatalf("input %v", body["input"])
	}
	q := h.run("quote", "img-up", "--input", `{"image_url":"`+id+`","scale":2}`)
	if q.code != 0 {
		t.Fatalf("quote: %d %s", q.code, q.stderr)
	}
	_ = json.Unmarshal(h.api.last("POST", "/v1/tasks").Body, &body)
	if body["input"].(map[string]any)["image_url"] != id || body["dry_run"] != true {
		t.Fatalf("quote body %v", body)
	}
	if h.api.countOf("POST", "/v1/files") != 0 || h.api.countOf("GET", "/v1/files/"+id) != 0 {
		t.Fatal("a file ID was uploaded or looked up")
	}
	// Anything else that is not a file is still refused, and names the three forms.
	bad := h.run("run", "upscale", "img-up", "--image-url", "file_short", "--no-wait")
	if bad.code != exitcode.Usage || !strings.Contains(bad.stderr, "neither a URL, a file ID nor a readable file") {
		t.Fatalf("bad ref: %d %s", bad.code, bad.stderr)
	}
}
