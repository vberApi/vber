package cmd

import "testing"

// A file that the output names twice is one download.
func TestCollectOutputsNamesEachFileOnce(t *testing.T) {
	refs := collectOutputs(map[string]any{
		"video_url": "https://cdn.test/v.mp4", "thumbnail_url": "https://cdn.test/l.jpg", "last_frame_url": "https://cdn.test/l.jpg",
	})
	if len(refs) != 2 || refs[0].Field != "video_url" || refs[1].Field != "last_frame_url" {
		t.Errorf("video refs = %+v", refs)
	}
	refs = collectOutputs(map[string]any{
		"image_url": "https://cdn.test/a.png", "image_urls": []any{"https://cdn.test/a.png", "https://cdn.test/b.png"},
	})
	if len(refs) != 2 || refs[0].URL != "https://cdn.test/a.png" || refs[1].URL != "https://cdn.test/b.png" {
		t.Errorf("image refs = %+v", refs)
	}
}
