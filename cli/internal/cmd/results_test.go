package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.vber.ai/cli/internal/exitcode"
)

// Regression: Ctrl-C while `run` waited for a paid task printed, with --json, only
// {"code":"interrupted"}: no task ID and no idempotency key, although the task was created and
// kept running. The documented recovery (rerun) then created and paid for a second task.
func TestInterruptedWaitNamesTheTaskAndKey(t *testing.T) {
	for _, jsonOut := range []bool{true, false} {
		h := newHarness(t).loggedIn()
		ctx, cancel := context.WithCancel(context.Background())
		h.ctx = ctx
		h.api.onPoll = cancel // Ctrl-C while the first poll is answered
		args := []string{"run", "video", "clip-1", "fox"}
		if jsonOut {
			args = append(args, "--json")
		}
		r := h.run(args...)
		cancel()
		if r.code != exitcode.Interrupted {
			t.Fatalf("json=%v: exit %d %s", jsonOut, r.code, r.stderr)
		}
		key := h.api.last("POST", "/v1/tasks").Header.Get("Idempotency-Key")
		if key == "" {
			t.Fatal("the task was created without an idempotency key")
		}
		if !jsonOut {
			if !strings.Contains(r.stderr, "tasks wait task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA") {
				t.Fatalf("text: %s", r.stderr)
			}
			continue
		}
		e := mustJSON(t, r.stderr)["error"].(map[string]any)
		if e["code"] != "interrupted" || e["task_id"] != "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA" || e["idempotency_key"] != key {
			t.Fatalf("json error: %v (key %s)", e, key)
		}
	}
	// Declining at the prompt runs nothing: no task, no key to report.
	h := newHarness(t).loggedIn()
	h.tty, h.stdinTTY = true, true
	h.stdin = "n\n"
	if r := h.run("run", "video", "clip-1", "fox"); r.code != exitcode.Interrupted || strings.Contains(r.stderr, "task_") {
		t.Fatalf("declined: %d %s", r.code, r.stderr)
	}
}

// Regression: a paid task whose files could not be saved printed only "✗ Video_url: …" (or a bare
// {"code":"failure"}): no task ID, cost or result URL, and the hint said to run the command again,
// which starts and pays for a new task.
func TestTaskSaveFailureShowsTheTask(t *testing.T) {
	for _, jsonOut := range []bool{false, true} {
		h := newHarness(t).loggedIn()
		h.api.goneResults = true // the download fails for good after the task succeeded
		dir := t.TempDir()
		args := []string{"run", "video", "clip-1", "fox", "-o", dir + "/"}
		if jsonOut {
			args = append(args, "--json")
		}
		r := h.run(args...)
		if r.code != exitcode.Failure {
			t.Fatalf("json=%v: exit %d\n%s%s", jsonOut, r.code, r.stdout, r.stderr)
		}
		if runs, _ := h.api.runs("/v1/tasks"); runs != 1 {
			t.Fatalf("%d tasks", runs)
		}
		hint := "tasks download task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA -o " + dir + "/"
		if jsonOut {
			task := mustJSON(t, r.stdout)
			if task["id"] != "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA" || task["cost"] != "0.6000" {
				t.Fatalf("the task is printed first: %s", r.stdout)
			}
			e := mustJSON(t, r.stderr)["error"].(map[string]any)
			if e["task_id"] != "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA" || e["exit_code"] != float64(1) ||
				!strings.Contains(e["hint"].(string), hint) || !strings.Contains(e["message"].(string), "not saved") {
				t.Fatalf("json error: %v", e)
			}
			continue
		}
		if !strings.Contains(r.stdout, "Succeeded") || !strings.Contains(r.stdout, "$0.6000") ||
			!strings.Contains(r.stdout, "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA") || !strings.Contains(r.stdout, "/cdn/task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA/out.mp4") {
			t.Fatalf("the result card is shown: %s", r.stdout)
		}
		if !strings.Contains(r.stderr, "The result was not saved") || !strings.Contains(r.stderr, hint) ||
			strings.Contains(r.stderr, "run the command again") {
			t.Fatalf("text error: %s", r.stderr)
		}
	}
}

func TestSyncImageSaveFailureShowsTheImage(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.api.goneResults = true
	dir := t.TempDir()
	r := h.run("run", "image", "pic-1", "fox", "-o", dir+"/", "--idempotency-key", "img-key-0001")
	if r.code != exitcode.Failure || !strings.Contains(r.stdout, "$0.0240") || !strings.Contains(r.stdout, "/cdn/img/one.png") ||
		!strings.Contains(r.stderr, "--idempotency-key img-key-0001") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	j := h.run("run", "image", "pic-1", "fox", "-o", dir+"/", "--json")
	e := mustJSON(t, j.stderr)["error"].(map[string]any)
	key := h.api.last("POST", "/v1/images/generations").Header.Get("Idempotency-Key")
	if j.code != exitcode.Failure || e["idempotency_key"] != key || e["request_id"] == nil || mustJSON(t, j.stdout)["cost"] != "0.0240" {
		t.Fatalf("json: %d %v\n%s", j.code, e, j.stdout)
	}
}

// Regression: an -o that could not take the result was found out only after the paid call: an
// existing image was kept while "saved" was printed, speech and transcripts were charged and then
// dropped with exit 2, and a path under a file failed after the task was paid for.
func TestOutputIsCheckedBeforeAnythingIsPaid(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	keep := writeFile(t, dir, "keep.png", []byte("old content"))
	hello := writeFile(t, dir, "hello.mp3", []byte("old audio"))
	notes := writeFile(t, dir, "notes.txt", []byte("old notes"))
	audio := writeFile(t, dir, "talk.wav", []byte("RIFF-audio"))
	blocked := writeFile(t, dir, "blocked", []byte("a file"))
	cases := []struct {
		args []string
		path string
	}{
		{[]string{"run", "image", "pic-1", "A red barn", "-o", keep}, "/v1/images/generations"},
		{[]string{"run", "image", "pic-1", "A red barn", "-p", "response_format=b64_json", "-o", keep}, "/v1/images/generations"},
		{[]string{"run", "audio", "voice-1", "hello world", "--voice", "ember", "-o", hello}, "/v1/audio/speech"},
		{[]string{"run", "audio", "ears-1", "--file", audio, "--language", "en", "-o", notes}, "/v1/audio/transcriptions"},
		{[]string{"run", "video", "clip-1", "fox", "-o", keep}, "/v1/tasks"},
		{[]string{"run", "video", "clip-1", "fox", "-o", blocked + "/sub/"}, "/v1/tasks"},
	}
	for _, c := range cases {
		r := h.run(c.args...)
		if r.code != exitcode.Usage || !strings.Contains(r.stderr, "nothing was run") {
			t.Fatalf("%v: %d %s", c.args, r.code, r.stderr)
		}
		if n := h.api.countOf("POST", c.path); n != 0 {
			t.Fatalf("%v: %d requests were sent before -o was refused", c.args, n)
		}
	}
	for p, want := range map[string]string{keep: "old content", hello: "old audio", notes: "old notes"} {
		if b, _ := os.ReadFile(p); string(b) != want {
			t.Fatalf("%s was changed: %q", p, b)
		}
	}
	// --force replaces.
	if r := h.run("run", "audio", "voice-1", "hello world", "--voice", "ember", "-o", hello, "--force"); r.code != 0 {
		t.Fatalf("--force: %d %s", r.code, r.stderr)
	}
	if b, _ := os.ReadFile(hello); string(b) != "ID3-audio-bytes" {
		t.Fatalf("--force did not replace: %q", b)
	}
}

// An image URL saved under a name that already exists (a derived name in a directory) is kept,
// and said so: "saved" was printed for a file that still held the old image.
func TestSyncImageKeptFileIsNotReportedSaved(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	old := writeFile(t, dir, "req_test0000000000000000000001-1.png", []byte("old content"))
	r := h.run("run", "image", "pic-1", "A red barn", "-o", dir+"/")
	if r.code != 0 || strings.Contains(r.stdout, "saved") || !strings.Contains(r.stdout, "kept") ||
		!strings.Contains(r.stdout, "already exists; --force to replace") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if b, _ := os.ReadFile(old); string(b) != "old content" {
		t.Fatalf("replaced without --force: %q", b)
	}
	// Inline (b64_json) images cannot be fetched again: a taken name gets a free one beside it.
	dir = t.TempDir()
	inline := writeFile(t, dir, "req_test0000000000000000000001-1.png", []byte("old inline"))
	r = h.run("run", "image", "pic-1", "A red barn", "-p", "response_format=b64_json", "-o", dir+"/")
	if r.code != 0 {
		t.Fatalf("b64: %d %s", r.code, r.stderr)
	}
	if b, _ := os.ReadFile(inline); string(b) != "old inline" {
		t.Fatalf("inline overwrote: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "req_test0000000000000000000001-1-2.png")); err != nil {
		t.Fatalf("the paid image was not written beside it: %v\n%s", err, r.stdout)
	}
}
