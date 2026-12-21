package ui

import (
	"io"
	"os"
	"strconv"

	"golang.org/x/term"
)

// Terminal describes the process's standard streams.
type Terminal struct {
	StdinTTY  bool
	StdoutTTY bool
	StderrTTY bool
	// Out and Err style stdout and stderr independently (piping stdout keeps stderr colourful).
	Out Style
	Err Style
	// WidthFunc returns the terminal width (0 when unknown).
	WidthFunc func() int
}

// Width is the current terminal width, or 0.
func (t Terminal) Width() int {
	if t.WidthFunc == nil {
		return 0
	}
	return t.WidthFunc()
}

// DetectTerminal inspects the real standard streams.
func DetectTerminal(stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) Terminal {
	t := Terminal{
		StdinTTY:  isTTY(stdin),
		StdoutTTY: isTTY(stdout),
		StderrTTY: isTTY(stderr),
	}
	if t.StdoutTTY || t.StderrTTY {
		enableVT(stdout)
		enableVT(stderr)
	}
	t.Out = Style{Mode: DetectColor(t.StdoutTTY, getenv)}
	t.Err = Style{Mode: DetectColor(t.StderrTTY, getenv)}
	fd := -1
	if f, ok := stdout.(*os.File); ok && t.StdoutTTY {
		fd = int(f.Fd())
	} else if f, ok := stderr.(*os.File); ok && t.StderrTTY {
		fd = int(f.Fd())
	}
	t.WidthFunc = func() int {
		if c, err := strconv.Atoi(getenv("COLUMNS")); err == nil && c > 0 {
			return c
		}
		if fd < 0 {
			return 0
		}
		w, _, err := term.GetSize(fd)
		if err != nil {
			return 0
		}
		return w
	}
	return t
}

func isTTY(v any) bool {
	f, ok := v.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// ReadSecret reads a line from a terminal without echo.
func ReadSecret(stdin io.Reader) (string, error) {
	f, ok := stdin.(*os.File)
	if !ok {
		return "", io.ErrUnexpectedEOF
	}
	b, err := term.ReadPassword(int(f.Fd()))
	return string(b), err
}
