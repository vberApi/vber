package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.vber.ai/cli/internal/exitcode"
	"go.vber.ai/cli/internal/webhook"
)

func mustJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return v
}

func TestModelsList(t *testing.T) {
	h := newHarness(t)
	r := h.run("models", "list")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	if !strings.HasPrefix(lines[0], "MODEL") || len(lines) != 5 {
		t.Fatalf("table:\n%s", r.stdout)
	}
	// Video first, prices rounded up to 4 dp, the unit beside the amount.
	if !strings.HasPrefix(lines[1], "clip-1") || !strings.Contains(lines[1], "$0.1290") || !strings.Contains(lines[1], "/s") {
		t.Fatalf("row: %q", lines[1])
	}
	if !strings.Contains(r.stdout, "$0.6000") || !strings.Contains(r.stdout, "/1M in") {
		t.Fatalf("token pricing:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, "\x1b") {
		t.Fatal("piped output must carry no escape sequences")
	}
	// Anonymous: no Authorization header at all.
	if got := h.api.last("GET", "/v1/models"); got.Header.Get("Authorization") != "" {
		t.Fatal("anonymous catalogue call sent a key")
	}

	j := h.run("models", "list", "--json")
	if j.code != 0 || mustJSON(t, j.stdout)["object"] != "list" {
		t.Fatalf("json: %d %s", j.code, j.stdout)
	}
}

func TestModelsGetRendersSchemaAndExample(t *testing.T) {
	h := newHarness(t)
	h.api.description = "Clips \x1b]0;owned\x07with audio."
	h.tty = true
	r := h.run("models", "get", "clip-1")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	for _, want := range []string{"Clip One", "--prompt", "--duration", "4–12", "480p | 720p", "image file or URL",
		"$0.2790924", "resolution 720p", "rounded up once to $0.0001", "vber run video clip-1 'a red fox' --duration 5", "Clips with audio."} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("missing %q in:\n%s", want, r.stdout)
		}
	}
	// Regression: the price table rounded every unit price up to 4 decimals ($0.2791 for the API's
	// "0.2790924"), overstating each line; unit prices are exact and only a charge is rounded, once.
	if strings.Contains(r.stdout, "$0.2791") || strings.Contains(r.stdout, "$0.1290") {
		t.Errorf("unit prices must be shown exactly, not rounded to 4 decimals:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout, "owned") || strings.Contains(r.stdout, "\x07") {
		t.Fatal("network text must be sanitised before it reaches a terminal")
	}
	nf := h.run("models", "get", "nope")
	if nf.code != exitcode.NotFound || !strings.Contains(nf.stderr, "model_not_found") || !strings.Contains(nf.stderr, "vber models list") {
		t.Fatalf("not found: %d %s", nf.code, nf.stderr)
	}
}

// A model retired within the last 90 days: the same exit code as an unknown model, the API's own
// message (when, and what replaces it), a hint that names the replacement, and the details
// unchanged under --json.
func TestModelRetired(t *testing.T) {
	h := newHarness(t)
	r := h.run("models", "get", "old-1")
	if r.code != exitcode.NotFound {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	for _, want := range []string{"The model old-1 was retired on 2027-03-01. Use talk-1 instead.", "model_retired",
		"run the same command with talk-1", "vber models get talk-1"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("missing %q in:\n%s", want, r.stderr)
		}
	}
	none := h.run("models", "get", "gone-1")
	if none.code != exitcode.NotFound || !strings.Contains(none.stderr, "no replacement is named") || !strings.Contains(none.stderr, "vber models list") {
		t.Fatalf("no replacement: %d %s", none.code, none.stderr)
	}
	for model, replacement := range map[string]any{"old-1": "talk-1", "gone-1": nil} {
		j := h.run("models", "get", model, "--json")
		var out struct {
			Error map[string]any `json:"error"`
		}
		if err := json.Unmarshal([]byte(j.stderr), &out); err != nil {
			t.Fatalf("%s --json: %v in %s", model, err, j.stderr)
		}
		e := out.Error
		d, _ := e["details"].(map[string]any)
		got, sent := d["replacement"]
		if j.code != exitcode.NotFound || e["type"] != "not_found_error" || e["code"] != "model_retired" || e["exit_code"] != float64(exitcode.NotFound) ||
			d["retired_at"] != float64(1803859200) || !sent || got != replacement {
			t.Fatalf("%s --json: %d %s", model, j.code, j.stderr)
		}
	}
}

func TestAuthLoginStatusLogout(t *testing.T) {
	h := newHarness(t)
	h.stdin = testKey + "\n"
	r := h.run("auth", "login", "--with-token")
	if r.code != 0 {
		t.Fatalf("login: %d %s", r.code, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, testKey) {
		t.Fatal("the key was printed")
	}
	cred := filepath.Join(h.cfgDir, "credentials.json")
	if runtime.GOOS != "windows" {
		st, err := os.Stat(cred)
		if err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("credentials file: %v %v", err, st)
		}
	}
	s := h.run("auth", "status", "--json")
	if s.code != 0 {
		t.Fatalf("status: %d %s", s.code, s.stderr)
	}
	v := mustJSON(t, s.stdout)
	if v["source"] != "file" || v["key"].(map[string]any)["name"] != "Laptop" || strings.Contains(s.stdout, testKey) {
		t.Fatalf("status json: %s", s.stdout)
	}
	if got := h.api.last("GET", "/v1/account"); got.Header.Get("Authorization") != "Bearer "+testKey {
		t.Fatal("the stored key is used")
	}
	if l := h.run("auth", "logout"); l.code != 0 {
		t.Fatal(l.stderr)
	}
	after := h.run("auth", "status")
	if after.code != exitcode.Auth || !strings.Contains(after.stderr, "vber auth login") {
		t.Fatalf("after logout: %d %s", after.code, after.stderr)
	}
}

func TestAuthLoginRejectsBadKeys(t *testing.T) {
	h := newHarness(t)
	h.stdin = "not-a-key\n"
	if r := h.run("auth", "login", "--with-token"); r.code != exitcode.Usage {
		t.Fatalf("malformed key: %d %s", r.code, r.stderr)
	}
	h.stdin = "sk-vb-wrong000000000000000000000000000000000000\n"
	r := h.run("auth", "login", "--with-token")
	if r.code != exitcode.Auth {
		t.Fatalf("invalid key: %d %s", r.code, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(h.cfgDir, "credentials.json")); err == nil {
		t.Fatal("a rejected key must not be stored")
	}
}

func TestInsecureBaseURLRefused(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.env["VBER_BASE_URL"] = "http://api.example.com"
	r := h.run("account")
	if r.code != exitcode.Usage || !strings.Contains(r.stderr, "plain HTTP") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestChatStreamsAndSanitises(t *testing.T) {
	h := newHarness(t).loggedIn()
	r := h.run("run", "chat", "talk-1", "hi")
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	// Piped output is the model's text verbatim, without a footer.
	if r.stdout != "Hello \x1b]0;evil\x07there.\n" {
		t.Fatalf("stdout %q", r.stdout)
	}
	req := h.api.last("POST", "/v1/chat/completions")
	if req.Header.Get("Idempotency-Key") == "" {
		t.Fatal("billable calls carry an Idempotency-Key")
	}
	var body map[string]any
	_ = json.Unmarshal(req.Body, &body)
	if body["stream"] != true || body["messages"].([]any)[0].(map[string]any)["content"] != "hi" {
		t.Fatalf("body %s", req.Body)
	}

	h.tty = true
	tr := h.run("run", "chat", "talk-1", "hi")
	if !strings.HasPrefix(tr.stdout, "Hello there.") {
		t.Fatalf("terminal output must be sanitised: %q", tr.stdout)
	}
	if !strings.Contains(tr.stderr, "3 in") || !strings.Contains(tr.stderr, "$0.0001") {
		t.Fatalf("footer: %q", tr.stderr)
	}
}

func TestChatJSONAndStdin(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.stdin = "piped question"
	r := h.run("run", "chat", "talk-1", "--json", "--system", "be brief")
	if r.code != 0 || mustJSON(t, r.stdout)["object"] != "chat.completion" {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	var body map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/chat/completions").Body, &body)
	msgs := body["messages"].([]any)
	if msgs[0].(map[string]any)["role"] != "system" || msgs[1].(map[string]any)["content"] != "piped question" {
		t.Fatalf("messages %v", msgs)
	}
	h.stdin = "diff --git a b"
	_ = h.run("run", "chat", "talk-1", "Review:", "-")
	_ = json.Unmarshal(h.api.last("POST", "/v1/chat/completions").Body, &body)
	if c := body["messages"].([]any)[0].(map[string]any)["content"]; c != "Review:\n\ndiff --git a b" {
		t.Fatalf("splice: %q", c)
	}
	b := h.run("run", "chat", "broke", "hi")
	if b.code != exitcode.Billing || !strings.Contains(b.stderr, "top up") {
		t.Fatalf("billing: %d %s", b.code, b.stderr)
	}
}

func TestRunVideoWaitsAndDownloads(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	r := h.run("run", "video", "clip-1", "a red fox", "--duration", "6", "--audio=false", "-p", "output=mp4", "--metadata", "order=42", "-o", dir+"/")
	if r.code != 0 {
		t.Fatalf("%d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	var body map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/tasks").Body, &body)
	in := body["input"].(map[string]any)
	if in["prompt"] != "a red fox" || in["duration"] != float64(6) || in["audio"] != false || in["output"] != "mp4" {
		t.Fatalf("input %v", in)
	}
	if _, ok := in["resolution"]; ok {
		t.Fatal("defaults are left to the server")
	}
	if body["metadata"].(map[string]any)["order"] != "42" {
		t.Fatalf("metadata %v", body["metadata"])
	}
	for _, f := range []string{"task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA-video.mp4", "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA-thumbnail.jpg"} {
		if st, err := os.Stat(filepath.Join(dir, f)); err != nil || st.Size() == 0 {
			t.Fatalf("%s not saved: %v", f, err)
		}
	}
	if !strings.Contains(r.stdout, "Succeeded") || !strings.Contains(r.stdout, "$0.6000") {
		t.Fatalf("result card:\n%s", r.stdout)
	}
	for _, req := range h.api.requests {
		if strings.HasPrefix(req.Path, "/cdn/") && req.Header.Get("Authorization") != "" {
			t.Fatal("the key was sent to a result URL")
		}
	}

	j := h.run("run", "video", "clip-1", "fox", "--json")
	v := mustJSON(t, j.stdout)
	if j.code != 0 || v["status"] != "succeeded" || v["object"] != "task" {
		t.Fatalf("json: %d %s", j.code, j.stdout)
	}
}

func TestRunVideoFailureExitCode(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.api.failTask = true
	r := h.run("run", "video", "clip-1", "fox", "--json")
	if r.code != exitcode.Content {
		t.Fatalf("failed task exit %d: %s", r.code, r.stderr)
	}
	if mustJSON(t, r.stdout)["status"] != "failed" {
		t.Fatal("the failed task is still printed on stdout")
	}
	e := mustJSON(t, r.stderr)["error"].(map[string]any)
	if e["code"] != "content_rejected" || e["task_id"] == nil || e["exit_code"] != float64(exitcode.Content) {
		t.Fatalf("error json %v", e)
	}
}

func TestRunNoWaitAndDryRun(t *testing.T) {
	h := newHarness(t).loggedIn()
	r := h.run("run", "video", "clip-1", "fox", "--no-wait", "--json")
	if r.code != 0 || mustJSON(t, r.stdout)["status"] != "queued" {
		t.Fatalf("%d %s", r.code, r.stdout)
	}
	q := h.run("run", "video", "clip-1", "fox", "--dry-run")
	if q.code != 0 || !strings.Contains(q.stdout, "$0.6000") {
		t.Fatalf("dry run: %d %s", q.code, q.stdout)
	}
	qq := h.run("quote", "clip-1", "--input", `{"prompt":"fox","duration":5}`, "--json")
	if qq.code != 0 || mustJSON(t, qq.stdout)["object"] != "quote" {
		t.Fatalf("quote: %d %s %s", qq.code, qq.stdout, qq.stderr)
	}
	var body map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/tasks").Body, &body)
	if body["dry_run"] != true {
		t.Fatal("quote sends dry_run")
	}
}

// A switch takes the value written after it, with "=" or without: "--audio false" turns it off and
// leaves the prompt alone.
func TestRunSwitchValues(t *testing.T) {
	h := newHarness(t).loggedIn()
	for _, c := range []struct {
		args   []string
		audio  any
		prompt string
	}{
		{[]string{"a fox", "--audio", "false"}, false, "a fox"},
		{[]string{"--audio", "false", "a fox"}, false, "a fox"},
		{[]string{"a fox", "--audio=false"}, false, "a fox"},
		{[]string{"a fox", "--audio", "true"}, true, "a fox"},
		{[]string{"--audio", "a fox"}, true, "a fox"},
		{[]string{"a fox"}, nil, "a fox"},
		{[]string{"--prompt", "false", "--audio"}, true, "false"},
		{[]string{"--no-wait", "false", "a fox"}, nil, "a fox"},
		{[]string{"--audio", "--", "false"}, true, "false"},
	} {
		r := h.run(append([]string{"run", "video", "clip-1", "--dry-run", "--json"}, c.args...)...)
		var body struct{ Input map[string]any }
		if r.code == 0 {
			_ = json.Unmarshal(h.api.last("POST", "/v1/tasks").Body, &body)
		}
		if r.code != 0 || body.Input["audio"] != c.audio || body.Input["prompt"] != c.prompt {
			t.Errorf("%v: exit %d, input %v, %s", c.args, r.code, body.Input, r.stderr)
		}
	}
}

func TestRunUsageErrors(t *testing.T) {
	h := newHarness(t).loggedIn()
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"run", "video", "clip-1", "fox", "--duration", "99"}, "--duration must be at most 12"},
		{[]string{"run", "video", "clip-1", "fox", "--resolution", "8k"}, "must be one of 480p, 720p"},
		{[]string{"run", "video", "clip-1"}, "missing --prompt"},
		{[]string{"run", "video", "clip-1", "fox", "--nope"}, "unknown flag"},
		{[]string{"run", "image", "clip-1", "fox"}, "run it with: vber run video clip-1"},
		{[]string{"run", "video", "--duration", "5", "clip-1"}, "put the model first"},
		{[]string{"run", "video", "clip-1", "fox", "--image-url", "/does/not/exist.png"}, "neither a URL, a file ID nor a readable file"},
		{[]string{"quote", "clip-1", "--input", "{bad"}, "not a JSON object"},
		{[]string{"tasks", "list", "--status", "done"}, "--status must be one of"},
		{[]string{"nosuchcommand"}, "Unknown command"},
	}
	for _, c := range cases {
		r := h.run(c.args...)
		if r.code != exitcode.Usage || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%v: exit %d, stderr %q (want %q)", c.args, r.code, r.stderr, c.want)
		}
	}
}

func TestRunHelpFromSchema(t *testing.T) {
	h := newHarness(t)
	r := h.run("run", "video", "clip-1", "--help")
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	for _, want := range []string{"Model parameters", "--duration", "4–12", "true, false", "Length of the output in seconds.", "The end.", "--image-url", "Files: a path", "--no-wait", "Example"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("missing %q:\n%s", want, r.stdout)
		}
	}
	k := h.run("run", "video", "--help")
	if k.code != 0 || !strings.Contains(k.stdout, "clip-1") || strings.Contains(k.stdout, "pic-1") {
		t.Fatalf("kind help lists only video models:\n%s", k.stdout)
	}
}

func TestRunUpscaleUploadsLocalFiles(t *testing.T) {
	h := newHarness(t).loggedIn()
	p := writeFile(t, t.TempDir(), "photo.png", []byte("\x89PNG"))
	r := h.run("run", "upscale", "img-up", "--image-url", p, "--scale", "2", "--no-wait")
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if string(h.api.files["file_1"]) != "\x89PNG" {
		t.Fatal("the bytes were not uploaded")
	}
	var body map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/tasks").Body, &body)
	if body["input"].(map[string]any)["image_url"] != "https://api.test/v1/files/file_1" {
		t.Fatalf("input %v", body["input"])
	}
	var fc map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/files").Body, &fc)
	if fc["content_type"] != "image/png" || fc["sha256"] == "" || fc["filename"] != "photo.png" {
		t.Fatalf("file create %v", fc)
	}
}

func TestRunSyncImage(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	r := h.run("run", "image", "pic-1", "a lighthouse", "--response-format", "b64_json", "-o", dir)
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*.png"))
	if len(matches) != 1 {
		t.Fatalf("b64 image not saved: %v\n%s", matches, r.stdout)
	}
	var body map[string]any
	_ = json.Unmarshal(h.api.last("POST", "/v1/images/generations").Body, &body)
	if body["model"] != "pic-1" || body["prompt"] != "a lighthouse" {
		t.Fatalf("sync endpoints take the input as the body: %v", body)
	}
	u := h.run("run", "image", "pic-1", "a lighthouse", "--json")
	if u.code != 0 || mustJSON(t, u.stdout)["cost"] != "0.0240" {
		t.Fatalf("%d %s", u.code, u.stdout)
	}
}

func TestTasksCommands(t *testing.T) {
	h := newHarness(t).loggedIn()
	l := h.run("tasks", "list")
	if l.code != 0 || !strings.Contains(l.stdout, "succeeded") || !strings.Contains(l.stdout, "42%") || !strings.Contains(l.stdout, "~$0.6000") {
		t.Fatalf("list:\n%s", l.stdout)
	}
	g := h.run("tasks", "get", "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA", "--json")
	if g.code != 0 || mustJSON(t, g.stdout)["id"] != "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA" {
		t.Fatalf("get: %d %s", g.code, g.stdout)
	}
	c := h.run("tasks", "cancel", "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VC")
	if c.code != 0 || !h.api.canceled["task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VC"] {
		t.Fatalf("cancel: %d %s", c.code, c.stderr)
	}
	w := h.run("tasks", "wait", "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VD", "--json")
	if w.code != 0 || mustJSON(t, w.stdout)["status"] != "succeeded" {
		t.Fatalf("wait: %d %s %s", w.code, w.stdout, w.stderr)
	}
	// A finished task reads its charge against the estimate it was quoted.
	d := h.run("tasks", "get", "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VD")
	if d.code != 0 || !strings.Contains(d.stdout, "$0.6000") || !strings.Contains(d.stdout, "estimate") ||
		strings.Contains(d.stdout, "estimate limit") {
		t.Fatalf("get:\n%s", d.stdout)
	}
	nf := h.run("tasks", "get", "bogus")
	if nf.code != exitcode.NotFound {
		t.Fatalf("not found: %d", nf.code)
	}
}

func TestTasksDownloadResumesAndKeeps(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	id := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VE"
	h.api.taskPolls[id] = 5 // already succeeded
	dest := filepath.Join(dir, id+"-video.mp4")
	// A partial download from an earlier, interrupted run.
	_ = os.WriteFile(dest+".part", []byte(strings.Repeat("v", 1000)), 0o600)
	_ = os.WriteFile(dest+".part.json", []byte(`{"validator":"\"e1\"","total":4096}`), 0o600)
	r := h.run("tasks", "download", id, "-o", dir, "--json")
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	v := mustJSON(t, r.stdout)
	files := v["files"].([]any)
	if len(files) != 2 || files[0].(map[string]any)["resumed"] != true {
		t.Fatalf("files %v", files)
	}
	if st, _ := os.Stat(dest); st.Size() != 4096 {
		t.Fatalf("size %d", st.Size())
	}
	var sawRange bool
	for _, req := range h.api.requests {
		if strings.HasSuffix(req.Path, "out.mp4") && req.Header.Get("Range") == "bytes=1000-" {
			sawRange = true
		}
	}
	if !sawRange {
		t.Fatal("the download did not resume with a Range request")
	}
	again := h.run("tasks", "download", id, "-o", dir, "--json")
	if mustJSON(t, again.stdout)["files"].([]any)[0].(map[string]any)["skipped"] != true {
		t.Fatalf("existing files are kept: %s", again.stdout)
	}
}

// Once a result's retention ended the API reports the output expired and leaves its links out:
// download says so instead of "no result files", and the task's details read "expired".
func TestTasksExpiredResults(t *testing.T) {
	h := newHarness(t).loggedIn()
	id := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VX"
	body := h.api.task(id, "succeeded", 100)
	body["output"], body["output_expired"] = nil, true
	h.api.fixed[id] = body
	r := h.run("tasks", "download", id, "-o", t.TempDir())
	if r.code == 0 || !strings.Contains(r.stderr, "expired") || !strings.Contains(r.stderr, "deleted") {
		t.Fatalf("download of an expired result: %d %q", r.code, r.stderr)
	}
	g := h.run("tasks", "get", id)
	if g.code != 0 || !strings.Contains(g.stdout, "expired") || strings.Contains(g.stdout, "expires") {
		t.Fatalf("details of an expired result: %d %s", g.code, g.stdout)
	}
}

func TestAccountAndUsage(t *testing.T) {
	h := newHarness(t).loggedIn()
	a := h.run("account")
	for _, want := range []string{"$48.6045", "$47.2090", "$151.3955 in the last 28 days", "Laptop", "CONCURRENCY", "QUEUED",
		"embedding", "20 after $348.6045 more", "clip-1 (video)", "not available"} {
		if !strings.Contains(a.stdout, want) {
			t.Errorf("account missing %q:\n%s", want, a.stdout)
		}
	}
	// One row per pool: the category, in use, limit, queued.
	if !regexp.MustCompile(`(?m)^\s+video\s+5\s+5\s+2\s`).MatchString(a.stdout) || !regexp.MustCompile(`(?m)^\s+text\s+3\s+200\s+—\s`).MatchString(a.stdout) {
		t.Errorf("account pools:\n%s", a.stdout)
	}
	u := h.run("usage", "--json")
	v := mustJSON(t, u.stdout)
	if v["key"].(map[string]any)["monthly_limit"] != "200.0000" || v["account"].(map[string]any)["month_spend"] != "51.3955" {
		t.Fatalf("usage json %s", u.stdout)
	}
	ut := h.run("usage")
	if !strings.Contains(ut.stdout, "26%") || !strings.Contains(ut.stdout, "none") {
		t.Fatalf("usage table:\n%s", ut.stdout)
	}
}

func TestWebhooksVerify(t *testing.T) {
	h := newHarness(t)
	secret := "whsec_cmdtest"
	h.env["VBER_WEBHOOK_SECRET"] = secret
	body := `{"id":"evt_1","object":"event","type":"task.succeeded","data":{}}`
	sig := webhook.Header(secret, time.Unix(1797000090, 0), []byte(body))
	h.stdin = body
	r := h.run("webhooks", "verify", "--header", "X-Vber-Signature: "+sig, "--json")
	if r.code != 0 || mustJSON(t, r.stdout)["type"] != "task.succeeded" {
		t.Fatalf("valid: %d %s %s", r.code, r.stdout, r.stderr)
	}
	h.stdin = strings.Replace(body, "evt_1", "evt_2", 1)
	bad := h.run("webhooks", "verify", "--header", sig)
	if bad.code != exitcode.Signature || !strings.Contains(bad.stderr, "no signature matches") {
		t.Fatalf("tampered: %d %s", bad.code, bad.stderr)
	}
	h.stdin = body
	h.env["VBER_WEBHOOK_SECRET"] = ""
	if r := h.run("webhooks", "verify", "--header", sig); r.code != exitcode.Usage {
		t.Fatalf("no secret: %d", r.code)
	}
}

func TestConfigProfiles(t *testing.T) {
	h := newHarness(t)
	delete(h.env, "VBER_BASE_URL")
	if r := h.run("config", "set", "base_url", "http://localhost:7080/v1", "--profile", "local"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	if r := h.run("config", "use", "local"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	g := h.run("config", "get", "base_url")
	if strings.TrimSpace(g.stdout) != "http://localhost:7080" {
		t.Fatalf("get: %q", g.stdout)
	}
	p := h.run("config", "profiles", "--json")
	var rows []map[string]any
	_ = json.Unmarshal([]byte(p.stdout), &rows)
	if len(rows) != 2 || rows[1]["name"] != "local" || rows[1]["current"] != true {
		t.Fatalf("profiles %s", p.stdout)
	}
	if r := h.run("config", "set", "output", "yaml"); r.code != exitcode.Usage {
		t.Fatal("invalid value accepted")
	}
	if r := h.run("config", "set", "output", "json"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	// output=json in the profile makes every command machine-readable.
	h.env["VBER_BASE_URL"] = h.api.srv.URL
	j := h.run("models", "list")
	if mustJSON(t, j.stdout)["object"] != "list" {
		t.Fatalf("profile output=json: %s", j.stdout)
	}
	if r := h.run("--profile", "../evil", "account"); r.code != exitcode.Usage {
		t.Fatalf("bad profile name: %d", r.code)
	}
	if r := h.run("config", "delete", "local"); r.code != 0 {
		t.Fatal(r.stderr)
	}
}

func TestNoColorAndJSONErrors(t *testing.T) {
	h := newHarness(t)
	h.tty, h.color = true, true
	r := h.run("models", "list")
	if !strings.Contains(r.stdout, "\x1b[") {
		t.Fatal("a colour terminal gets colour")
	}
	n := h.run("models", "list", "--no-color")
	if strings.Contains(n.stdout+n.stderr, "\x1b[") {
		t.Fatal("--no-color removes every escape sequence")
	}
	e := h.run("account", "--json")
	if e.code != exitcode.Auth {
		t.Fatalf("not logged in: %d", e.code)
	}
	v := mustJSON(t, e.stderr)["error"].(map[string]any)
	if v["code"] != "auth" || v["exit_code"] != float64(exitcode.Auth) {
		t.Fatalf("json error %v", v)
	}
}

func TestNetworkErrorExitCode(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.env["VBER_BASE_URL"] = "http://127.0.0.1:1"
	r := h.run("account")
	if r.code != exitcode.Network || !strings.Contains(r.stderr, "Could not reach") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestQueuedTasks(t *testing.T) {
	h := newHarness(t).loggedIn()
	l := h.run("tasks", "list")
	if l.code != 0 || !strings.Contains(l.stdout, "queued #3") {
		t.Fatalf("list shows the place in the queue:\n%s", l.stdout)
	}
	// wait follows a queued task through its queue positions to the end.
	h.api.queuedPolls = 3
	id := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VG"
	w := h.run("tasks", "wait", id, "--json")
	if w.code != 0 || mustJSON(t, w.stdout)["status"] != "succeeded" || h.api.taskPolls[id] < 5 {
		t.Fatalf("wait: %d polls %d %s %s", w.code, h.api.taskPolls[id], w.stdout, w.stderr)
	}
	g := h.run("tasks", "get", "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VH")
	if g.code != 0 || !strings.Contains(g.stdout, "queue") || !strings.Contains(g.stdout, "position 3") {
		t.Fatalf("get of a queued task:\n%s", g.stdout)
	}

	// Still queued at --timeout: exit 14, the position, and that it can be canceled for free.
	h.api.queuedPolls = 1000
	start := time.Unix(1797000100, 0)
	var ticks int64
	h.now = func() time.Time { ticks++; return start.Add(time.Duration(ticks) * time.Second) }
	q := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VJ"
	r := h.run("tasks", "wait", q, "--timeout", "3s")
	if r.code != exitcode.WaitTimeout || !strings.Contains(r.stderr, "Still queued (position") ||
		!strings.Contains(r.stderr, "vber tasks cancel "+q) || !strings.Contains(r.stderr, "The task carries on.") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	j := h.run("tasks", "wait", q, "--timeout", "3s", "--json")
	e := mustJSON(t, j.stderr)["error"].(map[string]any)
	if j.code != exitcode.WaitTimeout || e["status"] != "queued" || e["queue_position"] == nil || e["task_id"] != q {
		t.Fatalf("--json: %d %s", j.code, j.stderr)
	}
}

func TestCancelOnlyWhileQueued(t *testing.T) {
	h := newHarness(t).loggedIn()
	queued := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VK"
	c := h.run("tasks", "cancel", queued)
	if c.code != 0 || !h.api.canceled[queued] || !strings.Contains(c.stderr+c.stdout, "nothing was charged") {
		t.Fatalf("cancel of a queued task: %d %s %s", c.code, c.stdout, c.stderr)
	}
	started := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VL"
	h.api.started[started] = true
	r := h.run("tasks", "cancel", started)
	if r.code != exitcode.Conflict || !strings.Contains(r.stderr, "can no longer be canceled") ||
		!strings.Contains(r.stderr, "it is running and cannot be canceled now") || !strings.Contains(r.stderr, "vber tasks wait "+started) {
		t.Fatalf("cancel of a started task: %d %s", r.code, r.stderr)
	}
	if n := h.api.countOf("POST", "/v1/tasks/"+started+"/cancel"); n != 1 {
		t.Fatalf("a 409 is never retried: %d requests", n)
	}
	j := h.run("tasks", "cancel", started, "--json")
	e := mustJSON(t, j.stderr)["error"].(map[string]any)
	if j.code != exitcode.Conflict || e["code"] != "task_not_cancellable" || e["type"] != "conflict_error" || e["hint"] == nil {
		t.Fatalf("--json: %d %s", j.code, j.stderr)
	}
}

// A canceled task is described from what the API returned. Regression: a task support force-canceled
// after it started is canceled with a charge (settled by the cancel rules), the API
// answers a repeated cancel with it (200), and the CLI printed "it never started; nothing was
// charged" beside a task whose cost was $0.0467.
func TestCancelReportsTheRealCharge(t *testing.T) {
	h := newHarness(t).loggedIn()
	forced := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VM"
	body := h.api.task(forced, "canceled", 0)
	body["cost"], body["cost_estimate"], body["started_at"] = "0.0467", "0.0467", 1797000003
	h.api.fixed[forced] = body
	r := h.run("tasks", "cancel", forced)
	if r.code != 0 || strings.Contains(r.stderr, "nothing was charged") || strings.Contains(r.stderr, "never started") ||
		!strings.Contains(r.stderr, "already canceled") || !strings.Contains(r.stderr, "stopped by support after it started; charged $0.0467") {
		t.Fatalf("cancel of a force-canceled, charged task: %d %s", r.code, r.stderr)
	}
	g := h.run("tasks", "get", forced)
	if g.code != 0 || !strings.Contains(g.stdout, "$0.0467") || !strings.Contains(g.stdout, "stopped by support after it started") {
		t.Fatalf("get of a force-canceled, charged task: %d %s", g.code, g.stdout)
	}
	// Stopped after it started but released in full (nothing was billed for it).
	free := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VN"
	fb := h.api.task(free, "canceled", 0)
	fb["started_at"] = 1797000003
	h.api.fixed[free] = fb
	r = h.run("tasks", "cancel", free)
	if r.code != 0 || strings.Contains(r.stderr, "never started") || !strings.Contains(r.stderr, "stopped by support after it started; nothing was charged") {
		t.Fatalf("cancel of a force-canceled, released task: %d %s", r.code, r.stderr)
	}
	// Canceled while queued: free, and said so.
	queued := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VP"
	h.api.fixed[queued] = h.api.task(queued, "canceled", 0)
	r = h.run("tasks", "cancel", queued)
	if r.code != 0 || !strings.Contains(r.stderr, "Canceled "+queued) || !strings.Contains(r.stderr, "it never started; nothing was charged") {
		t.Fatalf("cancel of a task canceled while queued: %d %s", r.code, r.stderr)
	}
	g = h.run("tasks", "get", queued)
	if g.code != 0 || strings.Contains(g.stdout, "stopped by support") {
		t.Fatalf("get of a task canceled while queued: %d %s", g.code, g.stdout)
	}
}

// The task_not_cancellable hint follows the task's state, read after the refusal. Regression: every
// refusal said "this one will finish and be charged as usual", also for a task that had already
// succeeded and for one that failed with queue_timeout and was never charged; and a running task is
// not promised to run to the end (it can return to the queue and be cancelable again).
func TestNotCancellableHintFollowsTheTask(t *testing.T) {
	h := newHarness(t).loggedIn()
	done := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VQ"
	h.api.fixed[done] = h.api.task(done, "succeeded", 100)
	failed := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VR"
	fb := h.api.task(failed, "failed", 0)
	fb["error"] = map[string]any{"type": "rate_limit_error", "code": "queue_timeout",
		"message": "The task waited in the queue longer than the maximum queue time and was not started. Nothing was charged."}
	h.api.fixed[failed] = fb
	started := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VS"
	h.api.fixed[started] = h.api.task(started, "processing", 40)
	requeued := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VT"
	h.api.fixed[requeued] = h.api.task(requeued, "queued", 0) // the cancel is refused: it was running then
	cases := []struct {
		id, want string
	}{
		{done, "it has already finished (succeeded, cost $0.6000); get the result: vber tasks download " + done},
		{failed, "it has already finished (failed; nothing was charged); see why: vber tasks get " + failed},
		{started, "it is running and cannot be canceled now; it is charged only for what it produces, and if it returns to the queue it can be canceled again (follow it: vber tasks wait " + started + ")"},
		// Back in the queue after the 409 (a started task can return to queued).
		{requeued, "it is queued again and can be canceled now: vber tasks cancel " + requeued},
	}
	for _, c := range cases {
		r := h.run("tasks", "cancel", c.id)
		if r.code != exitcode.Conflict || !strings.Contains(r.stderr, c.want) {
			t.Fatalf("hint for %s: %d, want %q in\n%s", c.id, r.code, c.want, r.stderr)
		}
		if c.id != started && (strings.Contains(r.stderr, "will finish") || strings.Contains(r.stderr, "charged as usual")) {
			t.Fatalf("a finished task is not about to be charged:\n%s", r.stderr)
		}
		j := h.run("tasks", "cancel", c.id, "--json")
		e := mustJSON(t, j.stderr)["error"].(map[string]any)
		if j.code != exitcode.Conflict || e["code"] != "task_not_cancellable" || e["hint"] != c.want {
			t.Fatalf("--json hint for %s: %d %s", c.id, j.code, j.stderr)
		}
		if n := h.api.countOf("POST", "/v1/tasks/"+c.id+"/cancel"); n != 2 {
			t.Fatalf("a 409 is never retried: %d requests", n)
		}
	}
}

func TestPoolRefusals(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.api.queueFull = true
	r := h.run("run", "video", "clip-1", "A red fox", "--duration", "5", "--yes")
	if r.code != exitcode.RateLimit || !strings.Contains(r.stderr, "100 tasks for video models are already waiting; retry in") ||
		!strings.Contains(r.stderr, "vber tasks list --status queued") {
		t.Fatalf("queue_full: %d %s", r.code, r.stderr)
	}
	j := h.run("run", "video", "clip-1", "A red fox", "--duration", "5", "--yes", "--json")
	e := mustJSON(t, j.stderr)["error"].(map[string]any)
	d, _ := e["details"].(map[string]any)
	if e["code"] != "queue_full" || e["retry_after"] != float64(90) || d["queue_limit"] != float64(100) || d["category"] != "video" {
		t.Fatalf("queue_full --json: %s", j.stderr)
	}
	if _, ok := d["model"]; !ok {
		t.Fatalf("details are kept as the API sent them (model: null): %s", j.stderr)
	}

	h.api.unavailable = true
	before := h.api.countOf("POST", "/v1/chat/completions")
	c := h.run("run", "chat", "talk-1", "hi")
	if c.code != exitcode.RateLimit || !strings.Contains(c.stderr, "talk-1 is not available to this account") {
		t.Fatalf("limit 0: %d %s", c.code, c.stderr)
	}
	if n := h.api.countOf("POST", "/v1/chat/completions") - before; n != 1 {
		t.Fatalf("a pool whose limit is 0 is not retried: %d requests", n)
	}
}

// TestKeyConcurrencyLimitHint: a refusal by the API key's own concurrency limit names no pool; the
// hint says it is the key's, a limit of 0 is not retried and not "in use", and counts read right.
func TestKeyConcurrencyLimitHint(t *testing.T) {
	cases := []struct {
		limit    int
		want     string
		requests int
	}{
		{0, "this API key's concurrency limit is 0, so it can start nothing; raise it under API keys in the console", 1},
		{1, "the 1 slot for this API key is in use (a request or a started task); retry in 1s; its limit is set under API keys in the console", 0},
		{3, "all 3 slots for this API key are in use (requests and started tasks); retry in 1s", 0},
	}
	for _, c := range cases {
		t.Run(fmt.Sprint(c.limit), func(t *testing.T) {
			h := newHarness(t).loggedIn()
			h.api.keyLimit = &c.limit
			r := h.run("run", "chat", "talk-1", "hi")
			if r.code != exitcode.RateLimit || !strings.Contains(r.stderr, c.want) || strings.Contains(r.stderr, "0 slots") {
				t.Fatalf("exit %d: %s", r.code, r.stderr)
			}
			if n := h.api.countOf("POST", "/v1/chat/completions"); c.requests > 0 && n != c.requests {
				t.Fatalf("a key whose limit is 0 is not retried: %d requests", n)
			}
		})
	}
}

func TestWaitTimeout(t *testing.T) {
	h := newHarness(t).loggedIn()
	id := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VF"
	h.api.taskPolls[id] = -1000 // stays processing
	start := time.Unix(1797000100, 0)
	var ticks int64
	h.now = func() time.Time { ticks++; return start.Add(time.Duration(ticks) * time.Second) }
	r := h.run("tasks", "wait", id, "--timeout", "3s")
	if r.code != exitcode.WaitTimeout || !strings.Contains(r.stderr, "vber tasks wait "+id) {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestExitCodesAndVersion(t *testing.T) {
	h := newHarness(t)
	r := h.run("exit-codes", "--json")
	var rows []map[string]any
	if err := json.Unmarshal([]byte(r.stdout), &rows); err != nil || len(rows) != len(exitcode.Table) {
		t.Fatalf("%v %s", err, r.stdout)
	}
	// The --json shape is a public contract (vber.ai/developers/cli): exactly these snake_case keys on every row.
	for i, row := range rows {
		if len(row) != 3 || row["code"] == nil || row["name"] == nil || row["meaning"] == nil {
			t.Fatalf("row %d: want exactly code/name/meaning, got %v", i, row)
		}
	}
	if rows[0]["code"] != float64(0) || rows[0]["name"] != "ok" || rows[0]["meaning"] != "success" {
		t.Fatalf("first row: %v", rows[0])
	}
	v := h.run("version", "--json")
	if mustJSON(t, v.stdout)["version"] == nil {
		t.Fatal(v.stdout)
	}
	c := h.run("completion", "zsh")
	if c.code != 0 || !strings.Contains(c.stdout, "#compdef vber") {
		t.Fatalf("completion: %d", c.code)
	}
	help := h.run("--help")
	for _, g := range []string{"Generate", "Explore", "Account", "Setup", "Global flags"} {
		if !strings.Contains(help.stdout, g) {
			t.Errorf("help misses %q", g)
		}
	}
}

func TestRunAudio(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	out := filepath.Join(dir, "hello.mp3")
	r := h.run("run", "audio", "voice-1", "hello world", "--voice", "ember", "-o", out)
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if b, _ := os.ReadFile(out); string(b) != "ID3-audio-bytes" || !strings.Contains(r.stdout, "$0.0030") {
		t.Fatalf("speech: %q %s", b, r.stdout)
	}
	// Piped stdout without -o receives the audio itself.
	p := h.run("run", "audio", "voice-1", "hello world", "--voice", "ember")
	if p.stdout != "ID3-audio-bytes" {
		t.Fatalf("piped audio: %q", p.stdout)
	}
	if e := h.run("run", "audio", "voice-1", "hello world", "--voice", "ember", "-o", out); e.code != exitcode.Usage {
		t.Fatal("existing files are not overwritten without --force")
	}
	audio := writeFile(t, dir, "meeting.wav", []byte("RIFF....WAVE"))
	tr := h.run("run", "audio", "ears-1", "--file", audio, "--language", "en")
	if tr.code != 0 || strings.TrimSpace(tr.stdout) != "heard meeting.wav 12" {
		t.Fatalf("transcription: %d %q %s", tr.code, tr.stdout, tr.stderr)
	}
	if h.api.last("POST", "/v1/files") != nil {
		t.Fatal("transcriptions send the bytes in the request, not through /v1/files")
	}
}

// A model in preview says so in its detail, and its status passes through --json unchanged.
func TestPreviewModel(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.api.previewing = true

	g := h.run("models", "get", "clip-1")
	for _, want := range []string{"preview", "Preview", "not on sale yet"} {
		if g.code != 0 || !strings.Contains(g.stdout, want) {
			t.Errorf("detail misses %q: %d\n%s", want, g.code, g.stdout)
		}
	}
	if j := h.run("models", "get", "clip-1", "--json"); mustJSON(t, j.stdout)["status"] != "preview" {
		t.Fatalf("json passes the status through: %s", j.stdout)
	}
	h.api.previewing = false
	if g := h.run("models", "get", "clip-1"); strings.Contains(g.stdout, "Preview") {
		t.Fatalf("a model on sale is shown as a preview:\n%s", g.stdout)
	}
}

func TestRetiringModel(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.api.retiring = true

	l := h.run("models", "list")
	if l.code != 0 || !strings.Contains(l.stdout, "deprecated · retires 2027-01-11") {
		t.Fatalf("list marker: %d\n%s", l.code, l.stdout)
	}
	g := h.run("models", "get", "clip-1")
	for _, want := range []string{"Retires", "2027-01-11 00:00 UTC", "Replacement", "clip-2"} {
		if !strings.Contains(g.stdout, want) {
			t.Errorf("detail misses %q:\n%s", want, g.stdout)
		}
	}
	j := h.run("models", "get", "clip-1", "--json")
	if v := mustJSON(t, j.stdout); v["retires_at"] != float64(1799625600) || v["replacement"] != "clip-2" {
		t.Fatalf("json passes the fields through: %s", j.stdout)
	}

	// One warning line on stderr when the model is run or priced; never on stdout.
	const warning = "clip-1 retires on 2027-01-11 00:00 UTC; move to clip-2"
	for _, args := range [][]string{
		{"run", "video", "clip-1", "fox", "--dry-run"},
		{"quote", "clip-1", "--input", `{"prompt":"fox"}`},
	} {
		r := h.run(args...)
		if r.code != 0 || strings.Count(r.stderr, warning) != 1 || strings.Contains(r.stdout, "retires") {
			t.Fatalf("%v: %d\nstdout: %s\nstderr: %s", args, r.code, r.stdout, r.stderr)
		}
		// Silent for machines and with --quiet.
		for _, flag := range []string{"--json", "--quiet"} {
			if s := h.run(append(append([]string{}, args...), flag)...); s.code != 0 || strings.Contains(s.stderr+s.stdout, "retires") {
				t.Fatalf("%v %s: %d\nstdout: %s\nstderr: %s", args, flag, s.code, s.stdout, s.stderr)
			}
		}
	}

	// An active model, and a deprecated one without an end time, say nothing.
	h.api.retiring = false
	if r := h.run("quote", "clip-1", "--input", `{"prompt":"fox"}`); strings.Contains(r.stderr, "retires") {
		t.Fatalf("no warning expected: %s", r.stderr)
	}
	if g := h.run("models", "get", "clip-1"); strings.Contains(g.stdout, "Retires") || strings.Contains(g.stdout, "Replacement") {
		t.Fatalf("no retirement lines expected:\n%s", g.stdout)
	}
}

// The documented speech call names its text with --input, which is also the option that takes the
// whole input as JSON: for a model with a text parameter called input the flag carries the text.
func TestRunAudioInputFlagIsTheText(t *testing.T) {
	h := newHarness(t).loggedIn()
	out := filepath.Join(t.TempDir(), "hello.mp3")
	r := h.run("run", "audio", "voice-1", "--input", "hello world", "--voice", "ember", "-o", out)
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if b, _ := os.ReadFile(out); string(b) != "ID3-audio-bytes" {
		t.Fatalf("speech: %q", b)
	}
	// A JSON object keeps its meaning: the whole input.
	j := h.run("run", "audio", "voice-1", "--input", `{"input":"hello world","voice":"ember"}`, "-o", out, "--force")
	if j.code != 0 {
		t.Fatalf("json input: %d %s", j.code, j.stderr)
	}
	// For a model without a text parameter called input, text is still refused as not JSON.
	v := h.run("run", "video", "clip-1", "--input", "a fox")
	if v.code != 2 || !strings.Contains(v.stderr, "not a JSON object") {
		t.Fatalf("video: %d %s", v.code, v.stderr)
	}
}

// An embedding model runs from the CLI: one argument per text, the vectors to -o or a pipe, a
// summary on a terminal.
func TestRunEmbed(t *testing.T) {
	h := newHarness(t).loggedIn()
	out := filepath.Join(t.TempDir(), "vectors.json")
	r := h.run("run", "embed", "vec-1", "red fox", "arctic fox", "--dimensions", "4", "-o", out)
	if r.code != 0 {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	var saved struct {
		Data []struct {
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	b, _ := os.ReadFile(out)
	if err := json.Unmarshal(b, &saved); err != nil || len(saved.Data) != 2 || len(saved.Data[0].Embedding) != 4 {
		t.Fatalf("saved vectors: %v %s", err, b)
	}
	if !strings.Contains(r.stdout, "2 vector(s)") || !strings.Contains(r.stdout, "4 dimensions") || !strings.Contains(r.stdout, "$0.0001") {
		t.Fatalf("summary: %s", r.stdout)
	}
	// Piped (the harness is not a terminal) without -o: the API response itself.
	p := h.run("run", "embed", "vec-1", "red fox")
	if p.code != 0 || !strings.Contains(p.stdout, `"embedding"`) {
		t.Fatalf("piped: %d %s %s", p.code, p.stdout, p.stderr)
	}
	// A dry run prices it; no text is a usage error, before anything is sent.
	q := h.run("run", "embed", "vec-1", "red fox", "--dry-run", "--json")
	if q.code != 0 || !strings.Contains(q.stdout, `"cost_estimate": "0.0002"`) {
		t.Fatalf("dry run: %d %s %s", q.code, q.stdout, q.stderr)
	}
	// The model is found under its own kind only.
	w := h.run("run", "image", "vec-1", "x")
	if w.code != 2 || !strings.Contains(w.stderr, "run embed vec-1") {
		t.Fatalf("wrong kind: %d %s", w.code, w.stderr)
	}
}
