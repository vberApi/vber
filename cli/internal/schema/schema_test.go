package schema

import (
	"encoding/json"
	"testing"
)

const videoSchema = `{
  "type": "object",
  "required": ["video_url"],
  "properties": {
    "prompt": {"type": "string", "x-ui": "textarea", "maxLength": 5000},
    "video_url": {"type": "string", "format": "uri", "x-ui": "video-upload"},
    "duration": {"type": "integer", "minimum": 4, "maximum": 30, "default": 5},
    "scale": {"type": "number", "minimum": 1, "maximum": 8},
    "resolution": {"type": "string", "enum": ["480p", "720p"], "default": "720p"},
    "generate_audio": {"type": "boolean", "default": true},
    "reference_images": {"type": "array", "maxItems": 3, "items": {"type": "string", "format": "uri", "x-ui": "image-upload"}},
    "camera": {"type": "object"},
    "seed": {"type": ["integer", "null"]}
  }
}`

func params(t *testing.T) map[string]Param {
	t.Helper()
	var s map[string]any
	if err := json.Unmarshal([]byte(videoSchema), &s); err != nil {
		t.Fatal(err)
	}
	ps := Params(s)
	if ps[0].Name != "video_url" || ps[1].Name != "prompt" {
		t.Fatalf("order: required first, then prompt, got %s, %s", ps[0].Name, ps[1].Name)
	}
	m := map[string]Param{}
	for _, p := range ps {
		m[p.Name] = p
	}
	return m
}

func TestParamsKinds(t *testing.T) {
	m := params(t)
	checks := map[string]Kind{
		"prompt": String, "video_url": String, "duration": Integer, "scale": Number, "resolution": String,
		"generate_audio": Boolean, "reference_images": StringList, "camera": JSON, "seed": Integer,
	}
	for name, k := range checks {
		if m[name].Kind != k {
			t.Errorf("%s kind %v, want %v", name, m[name].Kind, k)
		}
	}
	if m["video_url"].Upload != "video" || m["reference_images"].Upload != "image" || m["prompt"].Upload != "" {
		t.Error("upload kinds come from x-ui")
	}
	if m["reference_images"].Flag != "reference-images" || m["reference_images"].MaxItems != 3 {
		t.Error("flag name and maxItems")
	}
	if !m["video_url"].Required || m["prompt"].Required {
		t.Error("required")
	}
	if m["reference_images"].TypeName() != "path|url…" || m["duration"].TypeName() != "int" {
		t.Error(m["reference_images"].TypeName(), m["duration"].TypeName())
	}
	if m["duration"].Range() != "4–30" || m["resolution"].Range() != "480p | 720p" {
		t.Error(m["duration"].Range(), m["resolution"].Range())
	}
}

func TestParse(t *testing.T) {
	m := params(t)
	if v, err := m["duration"].Parse("10"); err != nil || v != int64(10) {
		t.Error(v, err)
	}
	for _, bad := range []string{"3", "31", "ten", "5.5"} {
		if _, err := m["duration"].Parse(bad); err == nil {
			t.Errorf("duration %q accepted", bad)
		}
	}
	if _, err := m["resolution"].Parse("4k"); err == nil {
		t.Error("enum must be enforced")
	}
	if v, err := m["generate_audio"].Parse("false"); err != nil || v != false {
		t.Error(v, err)
	}
	if v, err := m["scale"].Parse("2.5"); err != nil || v != 2.5 {
		t.Error(v, err)
	}
	if _, err := m["scale"].Parse("NaN"); err == nil {
		t.Error("NaN accepted")
	}
	if v, err := m["camera"].Parse(`{"pan":"left"}`); err != nil || v.(map[string]any)["pan"] != "left" {
		t.Error(v, err)
	}
	if ParseLoose("5") != float64(5) || ParseLoose("hello") != "hello" || ParseLoose(`["a"]`).([]any)[0] != "a" {
		t.Error("ParseLoose")
	}
	if Format(float64(5)) != "5" || Format(2.5) != "2.5" || Format(true) != "true" {
		t.Error("Format")
	}
}
