//go:build !windows

package ui

import "io"

// enableVT is a no-op outside Windows: terminals interpret ANSI sequences natively.
func enableVT(io.Writer) {}
