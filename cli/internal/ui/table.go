package ui

import (
	"io"
	"strings"
)

// Align is a column alignment.
type Align int

// Alignments.
const (
	Left Align = iota
	Right
)

// Column describes one table column.
type Column struct {
	Title string
	Align Align
	// Flex columns shrink (with an ellipsis) when the table is wider than the terminal; the
	// rightmost flex column shrinks first.
	Flex bool
	// Min is the narrowest a flex column may become.
	Min int
	// Glue removes the gutter before this column (a unit right after a right-aligned amount).
	Glue bool
}

// Table is a borderless, aligned table: uppercase dim headers, two-space gutters, numbers right
// aligned. Cells may contain styling; widths are measured without it.
type Table struct {
	Columns []Column
	Rows    [][]string
}

// Add appends a row.
func (t *Table) Add(cells ...string) { t.Rows = append(t.Rows, cells) }

const gutter = "  "

// Render writes the table. maxWidth <= 0 means unlimited (piped output is never truncated).
func (t *Table) Render(w io.Writer, st Style, maxWidth int, indent string) error {
	n := len(t.Columns)
	widths := make([]int, n)
	for i, c := range t.Columns {
		widths[i] = Width(c.Title)
	}
	for _, row := range t.Rows {
		for i := 0; i < n && i < len(row); i++ {
			if cw := Width(row[i]); cw > widths[i] {
				widths[i] = cw
			}
		}
	}
	if maxWidth > 0 {
		total := Width(indent)
		for i := 1; i < n; i++ {
			if !t.Columns[i].Glue {
				total += len(gutter)
			}
		}
		for _, cw := range widths {
			total += cw
		}
		for i := n - 1; i >= 0 && total > maxWidth; i-- {
			c := t.Columns[i]
			if !c.Flex {
				continue
			}
			minW := c.Min
			if minW < Width(c.Title) {
				minW = Width(c.Title)
			}
			if cut := min(total-maxWidth, widths[i]-minW); cut > 0 {
				widths[i] -= cut
				total -= cut
			}
		}
	}
	var b strings.Builder
	line := func(cells []string, header bool) {
		b.WriteString(indent)
		var parts []string
		for i := 0; i < n; i++ {
			cell := ""
			if i < len(cells) {
				cell = cells[i]
			}
			if Width(cell) > widths[i] {
				cell = Truncate(stripANSI(cell), widths[i])
			}
			last := i == n-1
			switch {
			case t.Columns[i].Align == Right:
				cell = PadLeft(cell, widths[i])
			case !last:
				cell = Pad(cell, widths[i])
			}
			if header {
				cell = st.Dim(cell)
			}
			parts = append(parts, cell)
		}
		var row strings.Builder
		for i, p := range parts {
			if i > 0 && !t.Columns[i].Glue {
				row.WriteString(gutter)
			}
			row.WriteString(p)
		}
		b.WriteString(strings.TrimRight(row.String(), " "))
		b.WriteByte('\n')
	}
	titles := make([]string, n)
	for i, c := range t.Columns {
		titles[i] = strings.ToUpper(c.Title)
	}
	line(titles, true)
	for _, row := range t.Rows {
		line(row, false)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			i += escapeLen(s[i:])
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// KV renders aligned "label  value" lines (labels dim).
type KV struct {
	rows [][2]string
}

// Add appends a line; an empty value is skipped.
func (k *KV) Add(label, value string) {
	if value != "" {
		k.rows = append(k.rows, [2]string{label, value})
	}
}

// Render writes the lines; continuation lines of multi-line values are aligned under the value.
func (k *KV) Render(w io.Writer, st Style, indent string) error {
	lw := 0
	for _, r := range k.rows {
		if x := Width(r[0]); x > lw {
			lw = x
		}
	}
	var b strings.Builder
	for _, r := range k.rows {
		lines := strings.Split(r[1], "\n")
		b.WriteString(indent + st.Dim(Pad(r[0], lw)) + gutter + lines[0] + "\n")
		for _, l := range lines[1:] {
			b.WriteString(indent + strings.Repeat(" ", lw) + gutter + l + "\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
