package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"go.vber.ai/cli/internal/exitcode"
)

// runs counts the requests to path that were real runs (not dry runs).
func (f *fakeAPI) runs(path string) (runs, dryRuns int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.requests {
		if r.Method != "POST" || r.Path != path {
			continue
		}
		var b map[string]any
		_ = json.Unmarshal(r.Body, &b)
		if b["dry_run"] == true {
			dryRuns++
		} else {
			runs++
		}
	}
	return runs, dryRuns
}

func bodyOf(t *testing.T, r *recorded) map[string]any {
	t.Helper()
	if r == nil {
		t.Fatal("no such request")
	}
	var b map[string]any
	if err := json.Unmarshal(r.Body, &b); err != nil {
		t.Fatalf("body %s: %v", r.Body, err)
	}
	return b
}

func TestMaxCostEstimateReachesEveryRun(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	audio := writeFile(t, dir, "talk.wav", []byte("RIFF-audio"))
	runs := []struct {
		args []string
		path string
	}{
		{[]string{"run", "chat", "talk-1", "hi", "--max-cost-estimate", "0.75"}, "/v1/chat/completions"},
		{[]string{"run", "chat", "talk-1", "hi", "--max-cost-estimate", "$0.75", "--no-stream"}, "/v1/chat/completions"},
		{[]string{"run", "video", "clip-1", "fox", "--max-cost-estimate", "0.75", "--no-wait"}, "/v1/tasks"},
		{[]string{"run", "image", "pic-1", "fox", "--max-cost-estimate", ".5"}, "/v1/images/generations"},
		{[]string{"run", "audio", "voice-1", "hello world", "--voice", "ember", "--max-cost-estimate", "0.75", "-o", dir}, "/v1/audio/speech"},
		{[]string{"quote", "pic-1", "-p", "prompt=fox", "--max-cost-estimate", "0.75"}, "/v1/images/generations"},
	}
	for _, r := range runs {
		res := h.run(r.args...)
		if strings.HasPrefix(r.args[len(r.args)-1], ".") {
			// ".5" has no integer digit: refused locally before anything is sent.
			if res.code != exitcode.Usage {
				t.Fatalf("%v: %d %s", r.args, res.code, res.stderr)
			}
			continue
		}
		if res.code != 0 {
			t.Fatalf("%v: %d %s", r.args, res.code, res.stderr)
		}
		if got := bodyOf(t, h.api.last("POST", r.path))["max_cost_estimate"]; got != "0.7500" {
			t.Fatalf("%v sent max_cost_estimate %v", r.args, got)
		}
	}
	tr := h.run("run", "audio", "ears-1", "--file", audio, "--language", "en", "--max-cost-estimate", "0.75")
	if tr.code != 0 {
		t.Fatalf("transcription: %d %s", tr.code, tr.stderr)
	}
	if !strings.Contains(string(h.api.last("POST", "/v1/audio/transcriptions").Body), "name=\"max_cost_estimate\"\r\n\r\n0.7500\r\n") {
		t.Fatal("the transcription form carries max_cost_estimate")
	}
}

func TestMaxCostEstimateSourcesAndValidation(t *testing.T) {
	h := newHarness(t).loggedIn()
	sent := func(args ...string) any {
		t.Helper()
		if r := h.run(args...); r.code != 0 {
			t.Fatalf("%v: %d %s", args, r.code, r.stderr)
		}
		return bodyOf(t, h.api.last("POST", "/v1/images/generations"))["max_cost_estimate"]
	}
	if got := sent("run", "image", "pic-1", "fox"); got != nil {
		t.Fatalf("no limit unless one is set, sent %v", got)
	}
	if r := h.run("config", "set", "max_cost_estimate", "2"); r.code != 0 {
		t.Fatalf("config set: %d %s", r.code, r.stderr)
	}
	if got := sent("run", "image", "pic-1", "fox"); got != "2.0000" {
		t.Fatalf("profile limit: %v", got)
	}
	h.env["VBER_MAX_COST_ESTIMATE"] = "1.25"
	if got := sent("run", "image", "pic-1", "fox"); got != "1.2500" {
		t.Fatalf("the variable wins over the profile: %v", got)
	}
	if got := sent("run", "image", "pic-1", "fox", "--max-cost-estimate", "0.3"); got != "0.3000" {
		t.Fatalf("the flag wins: %v", got)
	}
	if got := sent("run", "image", "pic-1", "fox", "--max-cost-estimate", "none"); got != nil {
		t.Fatalf("none removes the limit: %v", got)
	}
	for _, bad := range []string{"abc", "0", "0.00001", "-1", "12345678"} {
		if r := h.run("run", "image", "pic-1", "fox", "--max-cost-estimate", bad); r.code != exitcode.Usage || !strings.Contains(r.stderr, "max-cost-estimate") {
			t.Fatalf("--max-cost-estimate %s: %d %s", bad, r.code, r.stderr)
		}
	}
	h.env["VBER_MAX_COST_ESTIMATE"] = "lots"
	if r := h.run("run", "image", "pic-1", "fox"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "VBER_MAX_COST_ESTIMATE") {
		t.Fatalf("a bad variable names itself: %d %s", r.code, r.stderr)
	}
	// The variable's former name is refused with the rename, never ignored: a limit someone set
	// would otherwise stop refusing requests without a word.
	delete(h.env, "VBER_MAX_COST_ESTIMATE")
	h.env["VBER_MAX_"+"COST"] = "1.25"
	if r := h.run("run", "image", "pic-1", "fox"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "was renamed VBER_MAX_COST_ESTIMATE") {
		t.Fatalf("former variable: exit %d, stderr %q", r.code, r.stderr)
	}
	delete(h.env, "VBER_MAX_"+"COST")
	for _, bad := range []string{"0", "x", "1.00001"} {
		if r := h.run("config", "set", "max_cost_estimate", bad); r.code != exitcode.Usage {
			t.Fatalf("config set max_cost_estimate %s: %d %s", bad, r.code, r.stderr)
		}
	}
	if r := h.run("config", "set", "confirm_above", "0"); r.code != 0 {
		t.Fatalf("confirm_above 0 asks before every run: %d %s", r.code, r.stderr)
	}
	if r := h.run("config", "get", "confirm_above"); strings.TrimSpace(r.stdout) != "0.0000" {
		t.Fatalf("stored as 4 decimals: %q", r.stdout)
	}
}

func TestMaxCostEstimateRefusalBeforeAnyWork(t *testing.T) {
	h := newHarness(t).loggedIn()
	r := h.run("run", "video", "clip-1", "fox", "--max-cost-estimate", "0.1")
	if r.code != exitcode.Billing || !strings.Contains(r.stderr, "exceeds max_cost_estimate") || !strings.Contains(r.stderr, "raise --max-cost-estimate") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if runs, _ := h.api.runs("/v1/tasks"); runs != 1 {
		// The gateway refuses it before any work: the fake records the refused request itself.
		t.Fatalf("one refused request, got %d", runs)
	}
	j := h.run("run", "video", "clip-1", "fox", "--max-cost-estimate", "0.1", "--json")
	e := mustJSON(t, j.stderr)["error"].(map[string]any)
	if j.code != exitcode.Billing || e["code"] != "max_cost_estimate_exceeded" || e["param"] != "max_cost_estimate" {
		t.Fatalf("json error: %d %v", j.code, e)
	}
	h.env["VBER_MAX_COST_ESTIMATE"] = "0.1"
	if r := h.run("run", "video", "clip-1", "fox"); !strings.Contains(r.stderr, "raise VBER_MAX_COST_ESTIMATE") {
		t.Fatalf("the hint names the variable: %s", r.stderr)
	}
	q := h.run("quote", "clip-1", "-p", "prompt=fox", "--max-cost-estimate", "0.1")
	if q.code != exitcode.Billing {
		t.Fatalf("a quote above its limit is refused like the run: %d %s", q.code, q.stderr)
	}
}

func TestQuoteShowsChargeBasisAndEstimateLimit(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.tty = true
	r := h.run("quote", "clip-1", "-p", "prompt=fox", "--max-cost-estimate", "5")
	if r.code != 0 || !strings.Contains(r.stdout, "Estimate  $0.6000") ||
		!strings.Contains(r.stdout, "  clip-1  ·  charged on actual usage  ·  estimate limit $5.0000  ·  nothing was run or charged") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	// The charge follows actual usage and can be above the estimate, with or without a limit on the
	// estimate: no line of a quote may read as a promise about the charge ("Up to", "never above").
	if strings.Contains(r.stdout, "never above") || strings.Contains(r.stdout, "Up to") {
		t.Fatalf("a quote with a limit promises a charge: %s", r.stdout)
	}
	r = h.run("quote", "clip-1", "-p", "prompt=fox")
	if r.code != 0 || strings.Contains(r.stdout, "Up to") || strings.Contains(r.stdout, "cap it") || !strings.Contains(r.stdout, "Estimate  $0.6000") ||
		!strings.Contains(r.stdout, "  clip-1  ·  charged on actual usage  ·  the charge can differ from the estimate  ·  nothing was run or charged") {
		t.Fatalf("no limit: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	j := h.run("quote", "clip-1", "-p", "prompt=fox", "--json")
	q := mustJSON(t, j.stdout)
	if q["charge_basis"] != "actual_usage" || q["max_cost_estimate"] != nil {
		t.Fatalf("json quote: %v", q)
	}
}

func TestInteractiveRunsConfirmTheEstimate(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.tty, h.stdinTTY = true, true

	// Above confirm_above (default $0.10): the estimate is shown and "n" runs nothing.
	h.stdin = "n\n"
	r := h.run("run", "video", "clip-1", "fox", "--max-cost-estimate", "1", "--no-wait")
	if r.code != exitcode.Interrupted || !strings.Contains(r.stderr, "Estimate $0.6000  ·  charged on actual usage") || strings.Contains(r.stderr, "Up to") ||
		!strings.Contains(r.stderr, "Run clip-1? [Y/n]") || !strings.Contains(r.stderr, "Not run; nothing was charged") {
		t.Fatalf("declined: %d\n%s", r.code, r.stderr)
	}
	if runs, dry := h.api.runs("/v1/tasks"); runs != 0 || dry != 1 {
		t.Fatalf("declined: %d runs, %d dry runs", runs, dry)
	}

	// Enter accepts; the run keeps its own idempotency key, the dry run gets another.
	h.stdin = "\n"
	r = h.run("run", "video", "clip-1", "fox", "--no-wait", "--idempotency-key", "my-key-1")
	if r.code != 0 {
		t.Fatalf("accepted: %d %s", r.code, r.stderr)
	}
	if runs, _ := h.api.runs("/v1/tasks"); runs != 1 {
		t.Fatalf("accepted: %d runs", runs)
	}
	h.api.mu.Lock()
	var keys []string
	for _, q := range h.api.requests {
		if q.Method == "POST" && q.Path == "/v1/tasks" {
			keys = append(keys, q.Header.Get("Idempotency-Key"))
		}
	}
	h.api.mu.Unlock()
	if last := keys[len(keys)-1]; last != "my-key-1" || keys[len(keys)-2] == "my-key-1" || keys[len(keys)-2] == "" {
		t.Fatalf("keys %v", keys)
	}
	// The confirmed estimate goes out as the run's max_cost_estimate: the run is refused if its
	// estimate has risen above what was agreed to. (It does not limit the charge.)
	if got := bodyOf(t, h.api.last("POST", "/v1/tasks"))["max_cost_estimate"]; got != "0.6000" {
		t.Fatalf("the confirmed amount is the run's max_cost_estimate, sent %v", got)
	}
	// Under a looser limit the confirmed estimate is the one sent: it is the smaller of the two.
	h.stdin = "y\n"
	if r := h.run("run", "video", "clip-1", "fox", "--no-wait", "--max-cost-estimate", "5"); r.code != 0 {
		t.Fatalf("accepted under a limit: %d %s", r.code, r.stderr)
	}
	if got := bodyOf(t, h.api.last("POST", "/v1/tasks"))["max_cost_estimate"]; got != "0.6000" {
		t.Fatalf("confirmed under --max-cost-estimate 5, sent %v", got)
	}

	// --yes skips the dry run entirely.
	h.stdin = "n\n"
	if r := h.run("run", "video", "clip-1", "fox", "--no-wait", "-y"); r.code != 0 || strings.Contains(r.stderr, "[Y/n]") {
		t.Fatalf("--yes: %d %s", r.code, r.stderr)
	}
	if _, dry := h.api.runs("/v1/tasks"); dry != 3 { // declined, accepted, accepted under a limit
		t.Fatalf("--yes sent a dry run (%d)", dry)
	}

	// Below the threshold the run starts without a question, and nothing was agreed to: the status
	// line calls it an estimate and no limit is invented.
	h.stdin = "n\n"
	if r := h.run("run", "image", "pic-1", "fox"); r.code != 0 || strings.Contains(r.stderr, "[Y/n]") || strings.Contains(r.stderr, "up to") {
		t.Fatalf("cheap run asked: %d %s", r.code, r.stderr)
	}
	if got := bodyOf(t, h.api.last("POST", "/v1/images/generations"))["max_cost_estimate"]; got != nil {
		t.Fatalf("an unconfirmed cheap run was sent with a limit of %v", got)
	}
	// confirm_above 0 asks before every run, chat included.
	if r := h.run("config", "set", "confirm_above", "0"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	if r := h.run("run", "image", "pic-1", "fox"); r.code != exitcode.Interrupted || !strings.Contains(r.stderr, "Estimate $0.0240") {
		t.Fatalf("confirm_above 0: %d %s", r.code, r.stderr)
	}
	if r := h.run("run", "chat", "talk-1", "hi"); r.code != exitcode.Interrupted || !strings.Contains(r.stderr, "Run talk-1?") {
		t.Fatalf("chat confirm: %d %s", r.code, r.stderr)
	}
	if runs, _ := h.api.runs("/v1/chat/completions"); runs != 0 {
		t.Fatal("a declined chat was sent")
	}
	// A confirmed chat turn is sent with its own estimate as the limit.
	h.stdin = "y\n"
	if r := h.run("run", "chat", "talk-1", "hi"); r.code != 0 {
		t.Fatalf("chat accepted: %d %s", r.code, r.stderr)
	}
	if got := bodyOf(t, h.api.last("POST", "/v1/chat/completions"))["max_cost_estimate"]; got != "0.0075" {
		t.Fatalf("confirmed chat turn sent max_cost_estimate %v", got)
	}

	// Scripts never see a prompt: no terminal on standard input, or --json.
	h.stdinTTY = false
	if r := h.run("run", "video", "clip-1", "fox", "--no-wait"); r.code != 0 || strings.Contains(r.stderr, "[Y/n]") {
		t.Fatalf("piped: %d %s", r.code, r.stderr)
	}
	h.stdinTTY = true
	if r := h.run("run", "video", "clip-1", "fox", "--no-wait", "--json"); r.code != 0 || strings.Contains(r.stderr, "[Y/n]") {
		t.Fatalf("json: %d %s", r.code, r.stderr)
	}
}

func TestChatREPLDeclinedTurnIsNotSent(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.tty, h.stdinTTY = true, true
	if r := h.run("config", "set", "confirm_above", "0"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	h.stdin = "first\nn\nsecond\ny\n/exit\n"
	r := h.run("run", "chat", "talk-1")
	if r.code != 0 || !strings.Contains(r.stderr, "not sent; nothing was charged") {
		t.Fatalf("%d\n%s", r.code, r.stderr)
	}
	if runs, _ := h.api.runs("/v1/chat/completions"); runs != 1 {
		t.Fatalf("%d turns sent", runs)
	}
	msgs := bodyOf(t, h.api.last("POST", "/v1/chat/completions"))["messages"].([]any)
	if len(msgs) != 1 || msgs[0].(map[string]any)["content"] != "second" {
		t.Fatalf("the declined turn stays out of the conversation: %v", msgs)
	}
}

func TestChatFooterNamesTheEstimateLimitCut(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.tty = true
	r := h.run("run", "chat", "talk-1", "hi", "--max-cost-estimate", "0.05")
	if r.code != 0 || !strings.Contains(r.stderr, "cut at the token limit (max-tokens, or what the estimate limit affords)") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}
