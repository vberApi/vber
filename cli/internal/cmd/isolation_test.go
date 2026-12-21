package cmd

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoInternalVocabulary enforces the information-isolation rule on the CLI and its documentation: nothing a
// user can read may name where requests are served from, what they cost the platform, or that
// any access variant exists. The words are assembled from pieces so this file does not match itself.
func TestNoInternalVocabulary(t *testing.T) {
	words := []string{
		"pro" + "vider", "up" + "stream", "chan" + "nel", "byte" + "plus", "volc" + "engine", "media" + "kit",
		"mod" + "elark", "rel" + "axed", "moder" + "ation", "vari" + "ant", "list" + "_price", "list " + "price",
		"mark" + "up", "mar" + "gin", "price" + "_adjust", "supports" + "_relaxed", "uncen" + "sored",
	}
	re := regexp.MustCompile(`(?i)` + strings.Join(words, "|"))
	root := filepath.Join("..", "..")
	var files []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "dist" || d.Name() == "bin" || strings.HasPrefix(d.Name(), ".")) && p != root {
			return filepath.SkipDir
		}
		if d.IsDir() || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		switch filepath.Ext(p) {
		case ".go", ".md", ".yml", ".yaml":
			files = append(files, p)
		}
		return nil
	})
	docs, _ := filepath.Glob(filepath.Join(root, "..", "docs", "cli*.md"))
	files = append(files, docs...)
	if len(files) < 10 {
		t.Fatalf("scanned only %d files", len(files))
	}
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if m := re.FindString(line); m != "" {
				t.Errorf("%s:%d mentions %q: %s", p, i+1, m, strings.TrimSpace(line))
			}
		}
	}
}
