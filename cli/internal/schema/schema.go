// Package schema turns a model's public input JSON Schema (GET /v1/models/{id}) into typed
// command-line parameters, and converts flag text back into JSON values.
package schema

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Kind is the value type of a parameter.
type Kind int

// Kinds.
const (
	String Kind = iota
	Integer
	Number
	Boolean
	StringList
	IntegerList
	NumberList
	JSON // objects, arrays of objects, anything else: given as JSON text
)

// Param is one top-level input property.
type Param struct {
	Name        string
	Flag        string
	Kind        Kind
	Enum        []string
	Default     any
	HasDefault  bool
	Minimum     *float64
	Maximum     *float64
	MaxItems    int
	Required    bool
	Upload      string // "image", "video", "audio", "file" when the value is a media URL (local paths are uploaded)
	Description string
	Textarea    bool
}

// Params lists the input properties in display order: required first, then the prompt, then
// uploads, then the rest alphabetically.
func Params(s map[string]any) []Param {
	props, _ := s["properties"].(map[string]any)
	required := map[string]bool{}
	for _, r := range asSlice(s["required"]) {
		if n, ok := r.(string); ok {
			required[n] = true
		}
	}
	out := make([]Param, 0, len(props))
	for name, raw := range props {
		p, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, param(name, p, required[name]))
	}
	rank := func(p Param) int {
		switch {
		case p.Required:
			return 0
		case p.Name == "prompt":
			return 1
		case p.Upload != "":
			return 2
		}
		return 3
	}
	sort.SliceStable(out, func(i, j int) bool {
		if ri, rj := rank(out[i]), rank(out[j]); ri != rj {
			return ri < rj
		}
		if out[i].Required && out[j].Required && (out[i].Name == "prompt") != (out[j].Name == "prompt") {
			return out[i].Name == "prompt"
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// FlagName maps a property name to its flag ("image_url" → "image-url").
func FlagName(prop string) string {
	return strings.ReplaceAll(strings.ToLower(prop), "_", "-")
}

func param(name string, p map[string]any, required bool) Param {
	out := Param{Name: name, Flag: FlagName(name), Required: required}
	out.Description, _ = p["description"].(string)
	if d, ok := p["default"]; ok {
		out.Default, out.HasDefault = d, true
	}
	ui, _ := p["x-ui"].(string)
	out.Textarea = ui == "textarea"
	out.Upload = uploadKind(ui, p)
	out.Minimum, out.Maximum = num(p["minimum"]), num(p["maximum"])
	out.Enum = enumStrings(p)
	switch typeOf(p) {
	case "string":
		out.Kind = String
	case "integer":
		out.Kind = Integer
	case "number":
		out.Kind = Number
	case "boolean":
		out.Kind = Boolean
	case "array":
		items, _ := p["items"].(map[string]any)
		if m, ok := p["maxItems"].(float64); ok {
			out.MaxItems = int(m)
		}
		switch typeOf(items) {
		case "string":
			out.Kind = StringList
			if out.Upload == "" {
				out.Upload = uploadKind(str(items["x-ui"]), items)
			}
			if len(out.Enum) == 0 {
				out.Enum = enumStrings(items)
			}
		case "integer":
			out.Kind = IntegerList
		case "number":
			out.Kind = NumberList
		default:
			out.Kind = JSON
		}
	default:
		out.Kind = JSON
	}
	return out
}

func uploadKind(ui string, p map[string]any) string {
	if strings.HasSuffix(ui, "-upload") {
		return strings.TrimSuffix(ui, "-upload")
	}
	if str(p["format"]) == "binary" {
		return "file"
	}
	return ""
}

func typeOf(p map[string]any) string {
	if p == nil {
		return ""
	}
	switch t := p["type"].(type) {
	case string:
		return t
	case []any: // ["string","null"]
		for _, x := range t {
			if s, ok := x.(string); ok && s != "null" {
				return s
			}
		}
	}
	if _, ok := p["enum"]; ok {
		return "string"
	}
	if _, ok := p["const"]; ok {
		return "string"
	}
	return ""
}

func enumStrings(p map[string]any) []string {
	var out []string
	for _, v := range asSlice(p["enum"]) {
		out = append(out, Format(v))
	}
	return out
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func num(v any) *float64 {
	if f, ok := v.(float64); ok {
		return &f
	}
	return nil
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// Format renders a JSON value as flag text.
func Format(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1e15 {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case nil:
		return "null"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// TypeName is the placeholder shown in help ("int", "string", "path|url"…).
func (p Param) TypeName() string {
	switch p.Kind {
	case Integer:
		return "int"
	case Number:
		return "number"
	case Boolean:
		return "bool"
	case JSON:
		return "json"
	}
	base := "string"
	if p.Upload != "" {
		base = "path|url"
	}
	switch p.Kind {
	case IntegerList:
		return "int…"
	case NumberList:
		return "number…"
	case StringList:
		return base + "…"
	}
	return base
}

// IsList reports whether the flag is repeatable.
func (p Param) IsList() bool {
	return p.Kind == StringList || p.Kind == IntegerList || p.Kind == NumberList
}

// Parse converts one flag value to its JSON value and checks enum membership and bounds.
func (p Param) Parse(text string) (any, error) {
	switch p.Kind {
	case String, StringList:
		if len(p.Enum) > 0 && !contains(p.Enum, text) {
			return nil, fmt.Errorf("--%s must be one of %s", p.Flag, strings.Join(p.Enum, ", "))
		}
		return text, nil
	case Integer, IntegerList:
		n, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("--%s expects an integer, got %q", p.Flag, text)
		}
		if err := p.bounds(float64(n)); err != nil {
			return nil, err
		}
		if len(p.Enum) > 0 && !contains(p.Enum, strconv.FormatInt(n, 10)) {
			return nil, fmt.Errorf("--%s must be one of %s", p.Flag, strings.Join(p.Enum, ", "))
		}
		return n, nil
	case Number, NumberList:
		f, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("--%s expects a number, got %q", p.Flag, text)
		}
		if err := p.bounds(f); err != nil {
			return nil, err
		}
		return f, nil
	case Boolean:
		b, err := strconv.ParseBool(strings.TrimSpace(text))
		if err != nil {
			return nil, fmt.Errorf("--%s expects true or false, got %q", p.Flag, text)
		}
		return b, nil
	}
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return nil, fmt.Errorf("--%s expects JSON: %w", p.Flag, err)
	}
	return v, nil
}

func (p Param) bounds(f float64) error {
	if p.Minimum != nil && f < *p.Minimum {
		return fmt.Errorf("--%s must be at least %s", p.Flag, Format(*p.Minimum))
	}
	if p.Maximum != nil && f > *p.Maximum {
		return fmt.Errorf("--%s must be at most %s", p.Flag, Format(*p.Maximum))
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ParseLoose converts "-p key=value" text: valid JSON is used as such, anything else is a string.
func ParseLoose(text string) any {
	var v any
	if err := json.Unmarshal([]byte(text), &v); err == nil {
		return v
	}
	return text
}

// Range describes the allowed values for help output ("4–30", "480p | 720p").
func (p Param) Range() string {
	switch {
	case len(p.Enum) > 0:
		return strings.Join(p.Enum, " | ")
	case p.Minimum != nil && p.Maximum != nil:
		return Format(*p.Minimum) + "–" + Format(*p.Maximum)
	case p.Minimum != nil:
		return "≥ " + Format(*p.Minimum)
	case p.Maximum != nil:
		return "≤ " + Format(*p.Maximum)
	}
	return ""
}
