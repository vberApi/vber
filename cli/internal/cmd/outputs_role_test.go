package cmd

import "testing"

// A result that says what each file is names its files so: the base and the layers of a layered
// image are told apart on disk, also when the output lists them twice.
func TestOutputsAreNamedAfterTheirRole(t *testing.T) {
	out := map[string]any{
		"image_urls": []any{"https://cdn.test/a.jpg", "https://cdn.test/b.png", "https://cdn.test/c.png"},
		"outputs": []any{
			map[string]any{"type": "image", "url": "https://cdn.test/a.jpg", "role": "base"},
			map[string]any{"type": "image", "url": "https://cdn.test/b.png", "role": "layer", "index": float64(0)},
			map[string]any{"type": "image", "url": "https://cdn.test/c.png", "role": "layer", "index": float64(1)},
		},
	}
	refs := collectOutputs(out)
	if len(refs) != 3 {
		t.Fatalf("refs = %+v", refs)
	}
	for i, want := range []string{"base", "layer-1", "layer-2"} {
		if refs[i].Stem != want {
			t.Errorf("file %d is named %q, want %q", i, refs[i].Stem, want)
		}
	}
	// No role: the field names the file, as before.
	plain := collectOutputs(map[string]any{"video_url": "https://cdn.test/v.mp4",
		"outputs": []any{map[string]any{"type": "video", "url": "https://cdn.test/v.mp4"}}})
	if len(plain) != 1 || plain[0].Stem != "" || fileStem(plain[0].Field) != "video" {
		t.Errorf("plain = %+v", plain)
	}
	// Two files of one role without an order do not take each other's name.
	used := map[string]bool{}
	if a, b := roleStem("cover", nil, used), roleStem("cover", nil, used); a != "cover" || b != "cover-2" {
		t.Errorf("stems = %q, %q", a, b)
	}
}
