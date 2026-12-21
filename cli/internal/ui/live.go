package ui

import (
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"time"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// Live is a single, redrawn status line on stderr (a spinner, optionally with a progress bar).
// On a non-terminal stream it is silent: Done/Fail still print their final line.
type Live struct {
	w       io.Writer
	st      Style
	enabled bool
	width   func() int

	mu      sync.Mutex
	text    string
	frac    float64 // <0: no bar
	suffix  string
	frame   int
	stop    chan struct{}
	stopped chan struct{}
	drawn   bool
}

// NewLive starts a live line. enabled is false for non-terminals and --quiet.
func NewLive(w io.Writer, st Style, enabled bool, width func() int, text string) *Live {
	l := &Live{w: w, st: st, enabled: enabled, width: width, text: text, frac: -1}
	if enabled {
		l.stop = make(chan struct{})
		l.stopped = make(chan struct{})
		go l.loop()
	}
	return l
}

func (l *Live) loop() {
	t := time.NewTicker(90 * time.Millisecond)
	defer t.Stop()
	defer close(l.stopped)
	l.draw()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
			l.draw()
		}
	}
}

// Set changes the text.
func (l *Live) Set(text string) {
	l.mu.Lock()
	l.text = text
	l.mu.Unlock()
}

// Progress shows a bar (frac in [0,1], or <0 to hide it) with a suffix such as "42%  0:31".
func (l *Live) Progress(frac float64, suffix string) {
	l.mu.Lock()
	l.frac, l.suffix = frac, suffix
	l.mu.Unlock()
}

func (l *Live) draw() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.frame = (l.frame + 1) % len(spinnerFrames)
	width := 80
	if l.width != nil {
		if w := l.width(); w > 0 {
			width = w
		}
	}
	line := "  " + l.st.Accent(spinnerFrames[l.frame]) + " " + l.text
	if l.frac >= 0 {
		barW := 24
		if width < 70 {
			barW = 12
		}
		line += "  " + Bar(l.st, l.frac, barW)
	}
	if l.suffix != "" {
		line += "  " + l.st.Dim(l.suffix)
	}
	if Width(line) > width-1 {
		line = Truncate(stripANSI(line), width-1)
	}
	fmt.Fprint(l.w, "\r\x1b[2K"+line)
	l.drawn = true
}

func (l *Live) clear() {
	if !l.enabled {
		return
	}
	close(l.stop)
	<-l.stopped
	l.mu.Lock()
	if l.drawn {
		fmt.Fprint(l.w, "\r\x1b[2K")
	}
	l.mu.Unlock()
	l.enabled = false
}

// Stop removes the line without a final message.
func (l *Live) Stop() { l.clear() }

// Done replaces the line with a success line.
func (l *Live) Done(text string) {
	l.clear()
	fmt.Fprintln(l.w, "  "+l.st.Success(GlyphOK)+" "+text)
}

// Fail replaces the line with a failure line.
func (l *Live) Fail(text string) {
	l.clear()
	fmt.Fprintln(l.w, "  "+l.st.Danger(GlyphFail)+" "+text)
}

// Bar renders a thin progress bar: accent for the done part, dim for the rest.
func Bar(st Style, frac float64, width int) string {
	if math.IsNaN(frac) || frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	if !st.Enabled() {
		done := int(math.Round(frac * float64(width)))
		return "[" + strings.Repeat("#", done) + strings.Repeat("-", width-done) + "]"
	}
	// Half-cell resolution with the heavy horizontal line.
	cells := frac * float64(width)
	full := int(cells)
	half := cells-float64(full) >= 0.5
	b := strings.Repeat("━", full)
	rest := width - full
	if half && rest > 0 {
		b += "╸"
		rest--
	}
	return st.Accent(b) + st.Dim(strings.Repeat("━", rest))
}
