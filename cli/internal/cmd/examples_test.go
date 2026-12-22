package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestHelpExamplesNameNoModel: a shipped binary cannot follow the catalogue, and a renamed model's
// old ID answers model_not_found once its transition ends. So help examples write a kind placeholder
// (`<chat-model-id>`) wherever a model ID goes, and point at `vber models list` for the real ones.
func TestHelpExamplesNameNoModel(t *testing.T) {
	modelArg := regexp.MustCompile(`(?:\brun [a-z]+|\bquote|\bmodels get|--model)\s+(\S+)`)
	placeholder := regexp.MustCompile(`^<[a-z]+(?:-[a-z]+)*-id>$`)
	seen := 0
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, m := range modelArg.FindAllStringSubmatch(c.Example, -1) {
			seen++
			if !placeholder.MatchString(m[1]) {
				t.Errorf("%q: example names the model %q; use a placeholder such as <chat-model-id>", c.CommandPath(), m[1])
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(NewRoot(&App{}))
	if seen < 8 {
		t.Fatalf("found %d model arguments in the help examples; the pattern no longer matches them", seen)
	}
}

// TestPipedExamplesReadThePipe: beside a prompt, `run chat` reads standard input only with a trailing
// "-"; an example without it would show a call that is charged and ignores what was piped.
func TestPipedExamplesReadThePipe(t *testing.T) {
	texts := map[string]string{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		texts[c.CommandPath()] = c.Example
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(NewRoot(&App{}))
	for _, rel := range []string{"docs/cli.md", "docs/cli.zh-TW.md", "skills/vber-cli/SKILL.md", "cli/README.md"} {
		// The published module has no documents beside it.
		if raw, err := os.ReadFile(filepath.Join("..", "..", "..", rel)); err == nil {
			texts[rel] = string(raw)
		}
	}
	piped := regexp.MustCompile("\\| vber run chat \\S+ (\"[^\n`#]*)")
	seen := 0
	for where, text := range texts {
		for _, m := range piped.FindAllStringSubmatch(text, -1) {
			seen++
			if !strings.HasSuffix(strings.TrimSpace(m[1]), " -") {
				t.Errorf("%s: %q ignores the piped input", where, m[0])
			}
		}
	}
	if seen == 0 {
		t.Fatal("no piped example found; the pattern no longer matches them")
	}
}
