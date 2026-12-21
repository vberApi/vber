package cmd

import (
	"regexp"
	"testing"

	"github.com/spf13/cobra"
)

// TestHelpExamplesNameNoModel: a shipped binary cannot follow the catalogue, and a renamed model's
// old ID answers model_not_found once its transition ends — and may name the supplier's product.
// So help examples write a kind placeholder (`<chat-model-id>`) wherever a model ID
// goes, and point at `vber models list` for the real ones.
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
