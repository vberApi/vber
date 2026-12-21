// Package build holds values stamped into the binary at link time (make cli-build):
//
//	-X go.vber.ai/cli/internal/build.Version=1.2.3
//	-X go.vber.ai/cli/internal/build.Commit=abc1234
//	-X go.vber.ai/cli/internal/build.Date=2026-12-14T00:00:00Z
//	-X go.vber.ai/cli/internal/build.DefaultBaseURL=https://api.example.com
//	-X go.vber.ai/cli/internal/build.ConsoleURL=https://www.example.com/en/console
package build

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

// Values overridden by -ldflags. The defaults describe a development build.
var (
	Version        = "dev"
	Commit         = ""
	Date           = ""
	DefaultBaseURL = "https://api.vber.ai"
	ConsoleURL     = "https://www.vber.ai/en/console"
)

// Info describes the running binary.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// Current returns the build information, falling back to the module's VCS stamp when the binary was
// built with plain `go build`.
func Current() Info {
	info := Info{Version: version(), Commit: Commit, Date: Date, Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	if info.Commit == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				switch s.Key {
				case "vcs.revision":
					if len(s.Value) >= 7 {
						info.Commit = s.Value[:7]
					}
				case "vcs.time":
					if info.Date == "" {
						info.Date = s.Value
					}
				}
			}
		}
	}
	return info
}

// UserAgent is sent with every request.
func UserAgent() string {
	return fmt.Sprintf("vber-cli/%s (%s; %s)", version(), runtime.GOOS, runtime.GOARCH)
}

// version is the stamped version, else the module version `go install go.vber.ai/cli/cmd/vber@v1.2.3`
// records in the binary (1.2.3), else "dev".
func version() string {
	if Version != "dev" {
		return Version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		return moduleVersion(bi.Main.Version)
	}
	return Version
}

// moduleVersion turns a main-module version into the CLI's spelling: v1.2.3 → 1.2.3; a local
// build's "(devel)" or an empty one → "dev".
func moduleVersion(v string) string {
	if !strings.HasPrefix(v, "v") {
		return "dev"
	}
	return strings.TrimSuffix(strings.TrimPrefix(v, "v"), "+incompatible")
}
