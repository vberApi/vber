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

func TestMaxCostReachesEveryRun(t *testing.T) {
	h := newHarness(t).loggedIn()
	dir := t.TempDir()
	audio := writeFile(t, dir, "talk.wav", []byte("RIFF-audio"))
	runs := []struct {
		args []string
		path string
	}{
		{[]string{"run", "chat", "talk-1", "hi", "--max-cost", "0.75"}, "/v1/chat/completions"},
		{[]string{"run", "chat", "talk-1", "hi", "--max-cost", "$0.75", "--no-stream"}, "/v1/chat/completions"},
		{[]string{"run", "video", "clip-1", "fox", "--max-cost", "0.75", "--no-wait"}, "/v1/tasks"},
		{[]string{"run", "image", "pic-1", "fox", "--max-cost", ".5"}, "/v1/images/generations"},
		{[]string{"run", "audio", "voice-1", "hello world", "--voice", "ember", "--max-cost", "0.75", "-o", dir}, "/v1/audio/speech"},
		{[]string{"quote", "pic-1", "-p", "prompt=fox", "--max-cost", "0.75"}, "/v1/images/generations"},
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
		if got := bodyOf(t, h.api.last("POST", r.path))["max_cost"]; got != "0.7500" {
			t.Fatalf("%v sent max_cost %v", r.args, got)
		}
	}
	tr := h.run("run", "audio", "ears-1", "--file", audio, "--language", "en", "--max-cost", "0.75")
	if tr.code != 0 {
		t.Fatalf("transcription: %d %s", tr.code, tr.stderr)
	}
	if !strings.Contains(string(h.api.last("POST", "/v1/audio/transcriptions").Body), "name=\"max_cost\"\r\n\r\n0.7500\r\n") {
		t.Fatal("the transcription form carries max_cost")
	}
}

func TestMaxCostSourcesAndValidation(t *testing.T) {
	h := newHarness(t).loggedIn()
	sent := func(args ...string) any {
		t.Helper()
		if r := h.run(args...); r.code != 0 {
			t.Fatalf("%v: %d %s", args, r.code, r.stderr)
		}
		return bodyOf(t, h.api.last("POST", "/v1/images/generations"))["max_cost"]
	}
	if got := sent("run", "image", "pic-1", "fox"); got != nil {
		t.Fatalf("no cap unless one is set, sent %v", got)
	}
	if r := h.run("config", "set", "max_cost", "2"); r.code != 0 {
		t.Fatalf("config set: %d %s", r.code, r.stderr)
	}
	if got := sent("run", "image", "pic-1", "fox"); got != "2.0000" {
		t.Fatalf("profile cap: %v", got)
	}
	h.env["VBER_MAX_COST"] = "1.25"
	if got := sent("run", "image", "pic-1", "fox"); got != "1.2500" {
		t.Fatalf("the variable wins over the profile: %v", got)
	}
	if got := sent("run", "image", "pic-1", "fox", "--max-cost", "0.3"); got != "0.3000" {
		t.Fatalf("the flag wins: %v", got)
	}
	if got := sent("run", "image", "pic-1", "fox", "--max-cost", "none"); got != nil {
		t.Fatalf("none removes the cap: %v", got)
	}
	for _, bad := range []string{"abc", "0", "0.00001", "-1", "12345678"} {
		if r := h.run("run", "image", "pic-1", "fox", "--max-cost", bad); r.code != exitcode.Usage || !strings.Contains(r.stderr, "max-cost") {
			t.Fatalf("--max-cost %s: %d %s", bad, r.code, r.stderr)
		}
	}
	h.env["VBER_MAX_COST"] = "lots"
	if r := h.run("run", "image", "pic-1", "fox"); r.code != exitcode.Usage || !strings.Contains(r.stderr, "VBER_MAX_COST") {
		t.Fatalf("a bad variable names itself: %d %s", r.code, r.stderr)
	}
	for _, bad := range []string{"0", "x", "1.00001"} {
		if r := h.run("config", "set", "max_cost", bad); r.code != exitcode.Usage {
			t.Fatalf("config set max_cost %s: %d %s", bad, r.code, r.stderr)
		}
	}
	if r := h.run("config", "set", "confirm_above", "0"); r.code != 0 {
		t.Fatalf("confirm_above 0 asks before every run: %d %s", r.code, r.stderr)
	}
	if r := h.run("config", "get", "confirm_above"); strings.TrimSpace(r.stdout) != "0.0000" {
		t.Fatalf("stored as 4 decimals: %q", r.stdout)
	}
}

func TestMaxCostRefusalBeforeAnyWork(t *testing.T) {
	h := newHarness(t).loggedIn()
	r := h.run("run", "video", "clip-1", "fox", "--max-cost", "0.1")
	if r.code != exitcode.Billing || !strings.Contains(r.stderr, "exceeds max_cost") || !strings.Contains(r.stderr, "raise --max-cost") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
	if runs, _ := h.api.runs("/v1/tasks"); runs != 1 {
		// The gateway refuses it before any work: the fake records the refused request itself.
		t.Fatalf("one refused request, got %d", runs)
	}
	j := h.run("run", "video", "clip-1", "fox", "--max-cost", "0.1", "--json")
	e := mustJSON(t, j.stderr)["error"].(map[string]any)
	if j.code != exitcode.Billing || e["code"] != "max_cost_exceeded" || e["param"] != "max_cost" {
		t.Fatalf("json error: %d %v", j.code, e)
	}
	h.env["VBER_MAX_COST"] = "0.1"
	if r := h.run("run", "video", "clip-1", "fox"); !strings.Contains(r.stderr, "raise VBER_MAX_COST") {
		t.Fatalf("the hint names the variable: %s", r.stderr)
	}
	q := h.run("quote", "clip-1", "-p", "prompt=fox", "--max-cost", "0.1")
	if q.code != exitcode.Billing {
		t.Fatalf("a capped quote is refused like the run: %d %s", q.code, q.stderr)
	}
}

func TestQuoteShowsChargeBasisAndCap(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.tty = true
	r := h.run("quote", "clip-1", "-p", "prompt=fox", "--max-cost", "5")
	if r.code != 0 || !strings.Contains(r.stdout, "Estimate  $0.6000") ||
		!strings.Contains(r.stdout, "  clip-1  ·  charged on actual usage  ·  never above $5.0000  ·  nothing was run or charged") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	// Regression: an uncapped quote said "Up to $X", but the charge follows actual usage and can be
	// higher (an upstream reporting more output than requested); only max_cost bounds it.
	r = h.run("quote", "clip-1", "-p", "prompt=fox")
	if r.code != 0 || strings.Contains(r.stdout, "Up to") || !strings.Contains(r.stdout, "Estimate  $0.6000") ||
		!strings.Contains(r.stdout, "  clip-1  ·  charged on actual usage  ·  set --max-cost to cap it  ·  nothing was run or charged") {
		t.Fatalf("uncapped: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	j := h.run("quote", "clip-1", "-p", "prompt=fox", "--json")
	q := mustJSON(t, j.stdout)
	if q["charge_basis"] != "actual_usage" || q["max_cost"] != nil {
		t.Fatalf("json quote: %v", q)
	}
}

func TestInteractiveRunsConfirmTheEstimate(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.tty, h.stdinTTY = true, true

	// Above confirm_above (default $0.10): the estimate is shown and "n" runs nothing.
	h.stdin = "n\n"
	r := h.run("run", "video", "clip-1", "fox", "--max-cost", "1", "--no-wait")
	if r.code != exitcode.Interrupted || !strings.Contains(r.stderr, "Up to $0.6000  ·  charged on actual usage") ||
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
	// Regression: "Up to $0.6000" was confirmed but the run went out uncapped, so an upstream that
	// reported more usage than requested was charged above the amount agreed to. A yes binds it.
	if got := bodyOf(t, h.api.last("POST", "/v1/tasks"))["max_cost"]; got != "0.6000" {
		t.Fatalf("the confirmed amount is the run's max_cost, sent %v", got)
	}
	// Under a looser cap the confirmed amount is still the bound: it is the smaller of the two.
	h.stdin = "y\n"
	if r := h.run("run", "video", "clip-1", "fox", "--no-wait", "--max-cost", "5"); r.code != 0 {
		t.Fatalf("accepted under a cap: %d %s", r.code, r.stderr)
	}
	if got := bodyOf(t, h.api.last("POST", "/v1/tasks"))["max_cost"]; got != "0.6000" {
		t.Fatalf("confirmed under --max-cost 5, sent %v", got)
	}

	// --yes skips the dry run entirely.
	h.stdin = "n\n"
	if r := h.run("run", "video", "clip-1", "fox", "--no-wait", "-y"); r.code != 0 || strings.Contains(r.stderr, "[Y/n]") {
		t.Fatalf("--yes: %d %s", r.code, r.stderr)
	}
	if _, dry := h.api.runs("/v1/tasks"); dry != 3 { // declined, accepted, accepted under a cap
		t.Fatalf("--yes sent a dry run (%d)", dry)
	}

	// Below the threshold the run starts without a question, and nothing was agreed to bind: the
	// status line calls it an estimate and no cap is invented.
	h.stdin = "n\n"
	if r := h.run("run", "image", "pic-1", "fox"); r.code != 0 || strings.Contains(r.stderr, "[Y/n]") || strings.Contains(r.stderr, "up to") {
		t.Fatalf("cheap run asked: %d %s", r.code, r.stderr)
	}
	if got := bodyOf(t, h.api.last("POST", "/v1/images/generations"))["max_cost"]; got != nil {
		t.Fatalf("an unconfirmed cheap run was capped at %v", got)
	}
	// confirm_above 0 asks before every run, chat included.
	if r := h.run("config", "set", "confirm_above", "0"); r.code != 0 {
		t.Fatal(r.stderr)
	}
	if r := h.run("run", "image", "pic-1", "fox"); r.code != exitcode.Interrupted || !strings.Contains(r.stderr, "Up to $0.0240") {
		t.Fatalf("confirm_above 0: %d %s", r.code, r.stderr)
	}
	if r := h.run("run", "chat", "talk-1", "hi"); r.code != exitcode.Interrupted || !strings.Contains(r.stderr, "Run talk-1?") {
		t.Fatalf("chat confirm: %d %s", r.code, r.stderr)
	}
	if runs, _ := h.api.runs("/v1/chat/completions"); runs != 0 {
		t.Fatal("a declined chat was sent")
	}
	// A confirmed chat turn is capped at its own estimate.
	h.stdin = "y\n"
	if r := h.run("run", "chat", "talk-1", "hi"); r.code != 0 {
		t.Fatalf("chat accepted: %d %s", r.code, r.stderr)
	}
	if got := bodyOf(t, h.api.last("POST", "/v1/chat/completions"))["max_cost"]; got != "0.0075" {
		t.Fatalf("confirmed chat turn sent max_cost %v", got)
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

func TestChatFooterNamesTheCostCut(t *testing.T) {
	h := newHarness(t).loggedIn()
	h.tty = true
	r := h.run("run", "chat", "talk-1", "hi", "--max-cost", "0.05")
	if r.code != 0 || !strings.Contains(r.stderr, "cut at the token or cost limit") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}
