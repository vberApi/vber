package cmd

import "testing"

func namesOf(refs []outputRef) []string {
	var out []string
	for _, r := range refs {
		out = append(out, r.Name)
	}
	return out
}

func wantNames(t *testing.T, output map[string]any, want ...string) {
	t.Helper()
	got := namesOf(collectOutputs(output))
	if len(got) != len(want) {
		t.Fatalf("names = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names = %q, want %q", got, want)
		}
	}
}

// A result that says what each file is names its files so: the base and the layers of a layered
// image are told apart on disk, also when the output lists them twice.
func TestOutputsAreNamedAfterTheirRole(t *testing.T) {
	wantNames(t, map[string]any{
		"image_urls": []any{"https://cdn.test/a.jpg", "https://cdn.test/b.png", "https://cdn.test/c.png"},
		"outputs": []any{
			map[string]any{"type": "image", "url": "https://cdn.test/a.jpg", "role": "base"},
			map[string]any{"type": "image", "url": "https://cdn.test/b.png", "role": "layer", "index": float64(0)},
			map[string]any{"type": "image", "url": "https://cdn.test/c.png", "role": "layer", "index": float64(1)},
		},
	}, "base.jpg", "layer-1.png", "layer-2.png")
	// No role: the field names the file, as before.
	wantNames(t, map[string]any{"video_url": "https://cdn.test/v.mp4",
		"outputs": []any{map[string]any{"type": "video", "url": "https://cdn.test/v.mp4"}}}, "video.mp4")
	// Two files of one role without an order do not take each other's name, nor do names that
	// differ in case only.
	wantNames(t, map[string]any{"outputs": []any{
		map[string]any{"url": "https://cdn.test/1.png", "role": "cover"},
		map[string]any{"url": "https://cdn.test/2.png", "role": "cover"},
		map[string]any{"url": "https://cdn.test/3.png", "role": "Cover"},
	}}, "cover.png", "cover-2.png", "Cover-3.png")
}

// A 3D result: the model first, its other formats, then what comes with it. A file under two members
// counts once, and what the API does not say yet (a new role, format or type) loses no file.
func TestOutputsOf3DResults(t *testing.T) {
	refs := collectOutputs(map[string]any{
		"thumbnail_url": "https://cdn.test/p/output.png",
		"model_url":     "https://cdn.test/g/output.glb",
		"model_urls":    map[string]any{"glb": "https://cdn.test/g/output.glb", "fbx": "https://cdn.test/f/output", "usdz": "https://cdn.test/u/output.usdz"},
		"outputs": []any{
			map[string]any{"type": "3d", "url": "https://cdn.test/g/output.glb", "format": "glb"},
			map[string]any{"type": "image", "url": "https://cdn.test/t1/output.png", "role": "texture", "name": "base_color", "index": float64(0)},
			map[string]any{"type": "image", "url": "https://cdn.test/t2/output.png", "role": "texture", "name": "normal", "index": float64(0)},
			map[string]any{"type": "3d", "url": "https://cdn.test/l/output.glb", "role": "low_poly", "format": "glb"},
			map[string]any{"type": "3d", "url": "https://cdn.test/x/output.step", "format": "step"},
			map[string]any{"type": "hologram", "url": "https://cdn.test/h/output.holo", "role": "../new role"},
			map[string]any{"type": "image", "url": "https://cdn.test/p/output.png", "role": "preview"},
			map[string]any{"type": "text", "text": "https://cdn.test/no-file.png"},
			"junk",
		},
	})
	want := []string{"model.glb", "model.fbx", "model.usdz", "texture-base-color-1.png", "texture-normal-1.png", "low-poly.glb", "model.step", "new-role.holo", "preview.png"}
	got := namesOf(refs)
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("names = %q, want %q", got, want)
		}
	}
	if len(got) != len(want) || refs[0].Field != "model_url" || refs[0].Type != "3d" || refs[0].Format != "glb" || refs[1].Format != "fbx" || refs[8].Role != "preview" {
		t.Fatalf("refs = %+v", refs)
	}
}

// Names the API gives keep the references between files; they are made harmless and never collide.
func TestGivenNamesAreKeptAndSafe(t *testing.T) {
	entry := func(url, name string) map[string]any {
		return map[string]any{"type": "3d", "url": "https://cdn.test/" + url, "filename": name}
	}
	wantNames(t, map[string]any{"outputs": []any{
		entry("a.obj", "chair.obj"), entry("b.mtl", "chair.mtl"), entry("c.png", "../../.ssh/keys"), entry("d.png", `C:\x\Chair.OBJ`),
		entry("e.png", "nul.png"), entry("f.png", "a b.png"), entry("g.glb", "..."),
	}}, "chair.obj", "chair.mtl", "keys", "Chair-2.OBJ", "_nul.png", "a b.png", "model.glb")
}
