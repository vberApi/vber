package ui

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestParseNanoAndUSD(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"48.6045", "$48.6045"},
		{"0.1289652", "$0.1290"}, // rounded up once to $0.0001
		{"0.12890001", "$0.1290"},
		{"0.1289", "$0.1289"},
		{"0", "$0.0000"},
		{"-1.2", "-$1.2000"},
		{"-0.00001", "$0.0000"}, // towards +inf: a credit is never overstated
		{"1234567.5", "$1,234,567.5000"},
	}
	for _, c := range cases {
		n, err := ParseNano(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if got := n.USD(); got != c.want {
			t.Errorf("USD(%s) = %s, want %s", c.in, got, c.want)
		}
	}
	for _, bad := range []string{"", "1.0000000001", "abc", "1e3", ".5", "--1"} {
		if _, err := ParseNano(bad); err == nil {
			t.Errorf("ParseNano(%q) accepted", bad)
		}
	}
	// Unit prices are exact: 4 to 9 decimals, never rounded (only a charge is, once).
	for in, want := range map[string]string{
		"0.2790924": "$0.2790924", "0.1290": "$0.1290", "0.129": "$0.1290", "2": "$2.0000",
		"0.000000125": "$0.000000125", "1234.56789": "$1,234.56789", "-0.0000001": "-$0.0000001",
	} {
		n, err := ParseNano(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got := n.ExactUSD(); got != want {
			t.Errorf("ExactUSD(%s) = %s, want %s", in, got, want)
		}
	}
	got := AlignDecimals([]string{"$0.2790924", "$1.1000", "—", "$12.000000125"})
	want := []string{"$0.2790924  ", "$1.1000     ", "—          ", "$12.000000125"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("AlignDecimals[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if Money("") != "—" || Money("x\x1b[31m") != "x" {
		t.Errorf("Money fallback: %q %q", Money(""), Money("x\x1b[31m"))
	}
}

func TestUnitsAndTimes(t *testing.T) {
	if got := ShortUnit("output_second", 1); got != "/s" {
		t.Error(got)
	}
	if got := ShortUnit("token_in", 1_000_000); got != "/1M in" {
		t.Error(got)
	}
	if got := MeterUnit("image", 1); got != "image" {
		t.Error(got)
	}
	if short, long := ShortUnit("token_cached_audio_in", 1_000_000), MeterUnit("token_cached_audio_in", 1_000_000); short != "/1M cached audio in" || !strings.HasSuffix(long, "cached audio input tokens") {
		t.Errorf("cached audio: %q, %q", short, long)
	}
	// A line charged by the started unit says so; the unit comes from the server and is cleaned.
	for _, tc := range []struct {
		per             int64
		increment, want string
	}{
		{1, "", "second of output"}, {1, "1", "started second of output"}, {1, "30", "second of output, in started units of 30"},
		{1, " 0.5\x1b[31m", "second of output, in started units of 0.5"},
	} {
		if got := StartedUnit(MeterUnit("output_second", tc.per), tc.per, tc.increment); got != tc.want {
			t.Errorf("increment %q: %q, want %q", tc.increment, got, tc.want)
		}
	}
	if got := StartedUnit(MeterUnit("token_in", 1_000_000), 1_000_000, "1"); got != "1M input tokens, in started units of 1" {
		t.Error(got)
	}
	if got := Bytes(482113); got != "482 KB" {
		t.Error(got)
	}
	if got := Bytes(12_400_000); got != "12.4 MB" {
		t.Error(got)
	}
	if got := Clock(75 * time.Second); got != "1:15" {
		t.Error(got)
	}
	if got := Duration(68 * time.Second); got != "1m 08s" {
		t.Error(got)
	}
	now := time.Unix(1_800_000_000, 0)
	if got := Ago(now.Add(-5*time.Minute).Unix(), now); got != "5m ago" {
		t.Error(got)
	}
	if got := Ago(now.Add(-10*time.Second).Unix(), now); got != "just now" {
		t.Error(got)
	}
}

func TestWidthTruncateSanitize(t *testing.T) {
	if Width("\x1b[1mabc\x1b[0m") != 3 {
		t.Error("ANSI must not count")
	}
	if Width("影片") != 4 {
		t.Error("wide characters count two cells")
	}
	if got := Truncate("seedance-2-5-flash", 8); got != "seedanc…" || Width(got) != 8 {
		t.Errorf("truncate: %q", got)
	}
	evil := "ok\x1b]0;pwned\x07\x1b[2J\x1b[31mred\x1b[0m\r\x00\u202etxt"
	if got := Sanitize(evil); got != "okredtxt" {
		t.Errorf("sanitize: %q", got)
	}
	if got := Sanitize("line1\nline2\ttab 中文"); got != "line1\nline2\ttab 中文" {
		t.Errorf("sanitize kept text: %q", got)
	}
	lines := Wrap("the quick brown fox jumps over the lazy dog", 15)
	for _, l := range lines {
		if Width(l) > 15 {
			t.Errorf("wrap line too long: %q", l)
		}
	}
	if len(Wrap("一二三四五六七八九十一二三四五六七八九十", 12)) < 2 {
		t.Error("CJK text must wrap between characters")
	}
}

func TestDetectColor(t *testing.T) {
	if DetectColor(true, env(map[string]string{"NO_COLOR": "1", "COLORTERM": "truecolor"})) != ColorNone {
		t.Error("NO_COLOR must win")
	}
	if DetectColor(false, env(nil)) != ColorNone {
		t.Error("pipes are plain")
	}
	if DetectColor(true, env(map[string]string{"TERM": "dumb"})) != ColorNone {
		t.Error("TERM=dumb is plain")
	}
	if DetectColor(false, env(map[string]string{"FORCE_COLOR": "1"})) == ColorNone {
		t.Error("FORCE_COLOR forces colour")
	}
	if DetectColor(true, env(map[string]string{"COLORTERM": "truecolor"})) != ColorTrue {
		t.Error("truecolor")
	}
	if DetectColor(true, env(map[string]string{"TERM": "xterm-256color"})) != Color256 {
		t.Error("256")
	}
	if (Style{}).Accent("x") != "x" || !strings.Contains((Style{Mode: ColorTrue}).Accent("x"), "245;165;36") {
		t.Error("accent is the brand amber in truecolor and nothing without colour")
	}
}

func TestTable(t *testing.T) {
	tb := Table{Columns: []Column{{Title: "Model"}, {Title: "Cost", Align: Right}, {Title: "Name", Flex: true, Min: 6}}}
	tb.Add("seedance-2-5", "$1.3955", "Seedance 2.5 with a long name")
	tb.Add("dev-chat", "$0.0001", "Dev")
	var b bytes.Buffer
	if err := tb.Render(&b, Style{}, 0, ""); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "MODEL") {
		t.Fatalf("table:\n%s", b.String())
	}
	// Right alignment: both costs end in the same column.
	if strings.Index(lines[1], "$1.3955")+7 != strings.Index(lines[2], "$0.0001")+7 {
		t.Errorf("cost column not aligned:\n%s", b.String())
	}
	b.Reset()
	_ = tb.Render(&b, Style{}, 32, "")
	for _, l := range strings.Split(strings.TrimRight(b.String(), "\n"), "\n") {
		if Width(l) > 32 {
			t.Errorf("line wider than the terminal: %q", l)
		}
	}
	if !strings.Contains(b.String(), "…") {
		t.Error("the flex column should be truncated with an ellipsis")
	}
}

func TestBar(t *testing.T) {
	if got := Bar(Style{}, 0.5, 10); got != "[#####-----]" {
		t.Error(got)
	}
	if got := Width(Bar(Style{Mode: ColorTrue}, 0.42, 20)); got != 20 {
		t.Errorf("bar width %d", got)
	}
}

func TestParseLimit(t *testing.T) {
	cases := []struct{ in, want string }{{"0.5", "0.5000"}, {"$2", "2.0000"}, {" 0.0100 ", "0.0100"}, {"1234567.1234", "1234567.1234"}, {"0", "0.0000"}}
	for _, c := range cases {
		got, _, err := ParseLimit(c.in)
		if err != nil || got != c.want {
			t.Errorf("ParseLimit(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"", ".5", "5.", "-1", "1e3", "0.00001", "12345678", "abc", "1,5", "$"} {
		if got, _, err := ParseLimit(in); err == nil {
			t.Errorf("ParseLimit(%q) = %q, want an error", in, got)
		}
	}
}
