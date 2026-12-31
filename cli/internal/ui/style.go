// Package ui renders the CLI's terminal output: colour discipline, aligned tables, spinners and
// progress bars. Colour is used for meaning only — the amber brand accent marks the one thing to
// look at (a price, a prompt, progress), status colours mark state, dim marks secondary text.
// Everything degrades to plain text when the stream is not a terminal, NO_COLOR is set or
// TERM=dumb.
package ui

import (
	"strconv"
	"strings"
)

// ColorMode is how much colour a stream supports.
type ColorMode int

// Colour modes.
const (
	ColorNone ColorMode = iota
	Color16
	Color256
	ColorTrue
)

// DetectColor decides the colour mode of a stream from the environment (https://no-color.org,
// CLICOLOR_FORCE / FORCE_COLOR, TERM, COLORTERM).
func DetectColor(isTTY bool, getenv func(string) string) ColorMode {
	if _, set := lookup(getenv, "NO_COLOR"); set {
		return ColorNone
	}
	forced := false
	for _, k := range []string{"CLICOLOR_FORCE", "FORCE_COLOR"} {
		if v, set := lookup(getenv, k); set && v != "0" && v != "false" {
			forced = true
		}
	}
	term := getenv("TERM")
	if !forced && (!isTTY || term == "dumb") {
		return ColorNone
	}
	ct := strings.ToLower(getenv("COLORTERM"))
	switch {
	case ct == "truecolor" || ct == "24bit":
		return ColorTrue
	case strings.Contains(term, "256color"):
		return Color256
	case getenv("WT_SESSION") != "": // Windows Terminal
		return ColorTrue
	default:
		return Color16
	}
}

func lookup(getenv func(string) string, k string) (string, bool) {
	v := getenv(k)
	return v, v != ""
}

// Style paints text for one stream.
type Style struct {
	Mode ColorMode
}

func (s Style) wrap(code, text string) string {
	if s.Mode == ColorNone || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

// Enabled reports whether any styling is applied.
func (s Style) Enabled() bool { return s.Mode != ColorNone }

// Bold text.
func (s Style) Bold(t string) string { return s.wrap("1", t) }

// Dim (secondary) text.
func (s Style) Dim(t string) string { return s.wrap("2", t) }

// Accent paints text in the brand amber.
func (s Style) Accent(t string) string {
	switch s.Mode {
	case ColorTrue:
		return s.wrap("38;2;245;165;36", t)
	case Color256:
		return s.wrap("38;5;214", t)
	case Color16:
		return s.wrap("33", t)
	}
	return t
}

// AccentBold is the accent in bold.
func (s Style) AccentBold(t string) string {
	if s.Mode == ColorNone {
		return t
	}
	return s.Bold(s.Accent(t))
}

// Success paints success. Status colours use the terminal's own palette so they respect its theme.
func (s Style) Success(t string) string { return s.wrap("32", t) }

// Danger paints errors.
func (s Style) Danger(t string) string { return s.wrap("31", t) }

// Warning paints warnings.
func (s Style) Warning(t string) string { return s.wrap("33", t) }

// Info paints neutral progress states.
func (s Style) Info(t string) string { return s.wrap("34", t) }

// Status renders a task status as a coloured dot and word.
func (s Style) Status(status string) string {
	dot := "●"
	switch status {
	case "succeeded", "active", "ready":
		return s.Success(dot) + " " + status
	case "failed", "suspended", "rejected":
		return s.Danger(dot) + " " + status
	case "canceled", "deprecated":
		return s.Dim(dot + " " + status)
	case "processing":
		return s.Accent(dot) + " " + status
	case "queued", "pending", "preview":
		return s.Info(dot) + " " + status
	case "restricted":
		return s.Warning(dot) + " " + status
	}
	return dot + " " + status
}

// Glyphs used across the CLI.
const (
	GlyphOK    = "✓"
	GlyphFail  = "✗"
	GlyphWarn  = "!"
	GlyphArrow = "→"
	GlyphDot   = "·"
)

// Link renders an OSC 8 hyperlink on capable terminals (the URL stays visible as the text).
func (s Style) Link(url string) string {
	if s.Mode == ColorNone {
		return url
	}
	return "\x1b]8;;" + url + "\x1b\\" + url + "\x1b]8;;\x1b\\"
}

// Pad right-pads to a display width.
func Pad(t string, width int) string {
	if w := Width(t); w < width {
		return t + strings.Repeat(" ", width-w)
	}
	return t
}

// PadLeft left-pads to a display width.
func PadLeft(t string, width int) string {
	if w := Width(t); w < width {
		return strings.Repeat(" ", width-w) + t
	}
	return t
}

// Itoa is strconv.Itoa (kept here so renderers need one import).
func Itoa(n int) string { return strconv.Itoa(n) }
