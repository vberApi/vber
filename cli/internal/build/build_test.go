package build

import "testing"

// A binary built by `go install go.vber.ai/cli/cmd/vber@v0.1.2` carries no -ldflags; it must still
// report 0.1.2, not "dev".
func TestModuleVersion(t *testing.T) {
	for in, want := range map[string]string{
		"v0.1.2":                               "0.1.2",
		"v0.1.3-0.20261221120000-abcdef123456": "0.1.3-0.20261221120000-abcdef123456",
		"(devel)":                              "dev",
		"":                                     "dev",
	} {
		if got := moduleVersion(in); got != want {
			t.Errorf("moduleVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
