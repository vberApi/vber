package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.vber.ai/cli/internal/ui"
)

const testKey = "sk-vb-cmdtest00000000000000000000000000000000000"

// fakeAPI is a small in-memory implementation of the public /v1 contract.
type fakeAPI struct {
	t   *testing.T
	srv *httptest.Server

	mu          sync.Mutex
	requests    []recorded
	taskPolls   map[string]int
	taskBodies  map[string]map[string]any
	files       map[string][]byte
	canceled    map[string]bool
	description string
	retiring    bool // clip-1 is deprecated with an end time and a replacement
	previewing  bool // clip-1 is a model in preview
	failTask    bool
	inlineImage string          // the b64_json of a generated image ("" = a PNG)
	fileSeq     int             // POST /v1/files issues file_1, file_2, …
	goneFiles   map[string]bool // files GET /v1/files/{id} answers 404 for (expired or deleted)
	goneResults bool            // result URLs (/cdn/…) answer 404: the download fails for good
	// cdn answers a result URL itself when it returns true.
	cdn    func(w http.ResponseWriter, r *http.Request) bool
	onPoll func() // runs on every GET /v1/tasks/{id} (e.g. to press Ctrl-C mid-wait)
	// failPoll answers the nth GET /v1/tasks/{id} itself when it returns true (a 503, a dropped connection).
	failPoll    func(w http.ResponseWriter, n int) bool
	queuedPolls int             // the first polls answer queued, at positions queuedPolls … 1
	started     map[string]bool // tasks that have started: a cancel answers 409 task_not_cancellable
	queueFull   bool            // POST /v1/tasks answers 429 queue_full
	unavailable bool            // chat answers 429 concurrency_limit_exceeded with a limit of 0
	keyLimit    *int            // chat answers 429 concurrency_limit_exceeded from the API key's own limit (no pool)

	// The asset library: files created with purpose "library", newest last, by ID.
	library     map[string]map[string]any
	libOrder    []string
	libraryFull bool // a library upload answers 400 invalid_parameter on size
	// libraryClosed: the account has not opened its library (uploads answer 400 on purpose);
	// libraryMinPaid and libraryPaid ("" = "0.0000") decide whether POST /v1/files/enable opens it.
	libraryClosed  bool
	libraryMinPaid string
	libraryPaid    string

	// fixed tasks answer GET /v1/tasks/{id} with this body as it is; a cancel answers it when it is
	// canceled (200, as the API answers a repeated cancel) and 409 task_not_cancellable otherwise (a
	// fixed queued task models one that was running at the cancel and returned to the queue after).
	fixed map[string]map[string]any
}

type recorded struct {
	Method, Path string
	Header       http.Header
	Body         []byte
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{t: t, taskPolls: map[string]int{}, taskBodies: map[string]map[string]any{}, files: map[string][]byte{}, canceled: map[string]bool{},
		goneFiles: map[string]bool{}, library: map[string]map[string]any{}, started: map[string]bool{}, fixed: map[string]map[string]any{}, description: "Fast clips with audio."}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) last(method, path string) *recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.requests) - 1; i >= 0; i-- {
		if f.requests[i].Method == method && f.requests[i].Path == path {
			r := f.requests[i]
			return &r
		}
	}
	return nil
}

func (f *fakeAPI) countOf(method, path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if r.Method == method && r.Path == path {
			n++
		}
	}
	return n
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Request-Id", "req_test0000000000000000000001")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiErr(w http.ResponseWriter, status int, typ, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"type": typ, "code": code, "message": msg, "request_id": "req_err000000000000000000000001"}})
}

var videoModel = map[string]any{
	"id": "clip-1", "object": "model", "display_name": "Clip One", "modality": "video",
	"task_types": []string{"text-to-video", "image-to-video"}, "mode": "async", "endpoint": "/v1/tasks",
	"status": "active", "tags": []string{"new"}, "created_at": 1797000000,
	"pricing": map[string]any{"currency": "USD", "type": "rates",
		"starting_price": map[string]any{"meter": "output_second", "per": 1, "price": "0.1289652", "conditions": map[string]any{"resolution": "480p"}},
		"items": []any{
			map[string]any{"meter": "output_second", "per": 1, "price": "0.1289652", "conditions": map[string]any{"resolution": "480p"}},
			map[string]any{"meter": "output_second", "per": 1, "price": "0.2790924", "conditions": map[string]any{"resolution": "720p"}},
		}},
}

var videoSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"prompt":     map[string]any{"type": "string", "x-ui": "textarea"},
		"image_url":  map[string]any{"type": "string", "format": "uri", "x-ui": "image-upload"},
		"duration":   map[string]any{"type": "integer", "minimum": 4, "maximum": 12, "default": 5, "description": "Length of the output in seconds. " + strings.Repeat("A long text wraps and is never cut. ", 4) + "The end."},
		"resolution": map[string]any{"type": "string", "enum": []string{"480p", "720p"}, "default": "720p"},
		"audio":      map[string]any{"type": "boolean", "default": true},
		"output":     map[string]any{"type": "string"}, // collides with --output: reachable through -p
	},
	"required": []string{"prompt"},
}

var upscaleModel = map[string]any{
	"id": "img-up", "object": "model", "display_name": "Image Up", "modality": "image",
	"task_types": []string{"image-upscale"}, "mode": "async", "endpoint": "/v1/tasks", "status": "active", "tags": []string{},
	"created_at": 1797000000, "pricing": map[string]any{"currency": "USD", "type": "rates", "starting_price": nil, "items": []any{}},
}

var imageModel = map[string]any{
	"id": "pic-1", "object": "model", "display_name": "Pic One", "modality": "image",
	"task_types": []string{"text-to-image"}, "mode": "sync", "endpoint": "/v1/images/generations", "status": "active",
	"tags": []string{}, "created_at": 1797000000,
	"pricing": map[string]any{"currency": "USD", "type": "rates", "starting_price": map[string]any{"meter": "image", "per": 1, "price": "0.024"},
		"items": []any{map[string]any{"meter": "image", "per": 1, "price": "0.024"}}},
}

var meshModel = map[string]any{
	"id": "mesh-1", "object": "model", "display_name": "Mesh One", "modality": "3d", "task_types": []string{"image-to-3d"},
	"mode": "async", "endpoint": "/v1/tasks", "status": "active", "tags": []string{}, "created_at": 1797000000,
	"pricing": map[string]any{"currency": "USD", "type": "rates", "starting_price": nil, "items": []any{}},
}

var chatModel = map[string]any{
	"id": "talk-1", "object": "model", "display_name": "Talk", "modality": "text", "task_types": []string{"chat"},
	"mode": "sync", "endpoint": "/v1/chat/completions", "status": "active", "tags": []string{}, "created_at": 1797000000,
	"pricing": map[string]any{"currency": "USD", "type": "rates", "starting_price": map[string]any{"meter": "token_in", "per": 1000000, "price": "0.6"},
		"items": []any{map[string]any{"meter": "token_in", "per": 1000000, "price": "0.6"}}},
}

func audioModel(id, endpoint string) map[string]any {
	return map[string]any{
		"id": id, "object": "model", "display_name": id, "modality": "audio", "task_types": []string{"audio"},
		"mode": "sync", "endpoint": endpoint, "status": "active", "tags": []string{}, "created_at": 1797000000,
		"pricing": map[string]any{"currency": "USD", "type": "rates", "starting_price": nil, "items": []any{}},
	}
}

// video is clip-1, as a model on its way out when retiring is set.
func (f *fakeAPI) video() map[string]any {
	if !f.retiring && !f.previewing {
		return videoModel
	}
	out := map[string]any{}
	for k, v := range videoModel {
		out[k] = v
	}
	if f.previewing {
		out["status"] = "preview"
		return out
	}
	out["status"], out["retires_at"], out["replacement"] = "deprecated", int64(1799625600), "clip-2"
	return out
}

func withDetail(m map[string]any, schema map[string]any, desc string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	out["description"] = desc
	out["input_schema"] = schema
	out["output_schema"] = map[string]any{"type": "object"}
	out["examples"] = []any{map[string]any{"title": "Demo", "input": map[string]any{"prompt": "a red fox", "duration": 5}}}
	return out
}

// priced does what the gateway does before any work: a request whose estimate is above its
// max_cost_estimate is refused (402 max_cost_estimate_exceeded) and a dry run is answered with the quote. It reports
// whether it answered.
func priced(w http.ResponseWriter, req map[string]any, estimate string) bool {
	var capUSD any
	if mc, _ := req["max_cost_estimate"].(string); mc != "" {
		est, _ := ui.ParseNano(estimate)
		limit, _ := ui.ParseNano(mc)
		if est > limit {
			writeJSON(w, 402, map[string]any{"error": map[string]any{"type": "billing_error", "code": "max_cost_estimate_exceeded", "param": "max_cost_estimate",
				"message":    fmt.Sprintf("The estimated cost of this request (%s) exceeds max_cost_estimate (%s). Nothing was charged.", estimate, mc),
				"request_id": "req_err000000000000000000000002"}})
			return true
		}
		capUSD = mc
	}
	if req["dry_run"] == true {
		writeJSON(w, 200, map[string]any{"object": "quote", "cost_estimate": estimate, "currency": "USD", "charge_basis": "actual_usage", "max_cost_estimate": capUSD})
		return true
	}
	return false
}

func (f *fakeAPI) task(id, status string, progress int) map[string]any {
	t := map[string]any{
		"id": id, "object": "task", "model": "clip-1", "status": status, "progress": progress, "output": nil, "error": nil,
		"cost": nil, "cost_estimate": "0.6000", "max_cost_estimate": nil, "currency": "USD", "usage": nil, "created_at": 1797000000,
		"queue_position": nil, "queued_at": nil, "started_at": nil, "completed_at": nil, "expires_at": 1797604800, "metadata": map[string]any{},
	}
	switch status {
	case "queued":
		t["queue_position"], t["queued_at"] = 1, 1797000000
	case "processing":
		t["started_at"] = 1797000003
	case "succeeded":
		t["output"] = map[string]any{"video_url": f.srv.URL + "/cdn/" + id + "/out.mp4", "thumbnail_url": f.srv.URL + "/cdn/" + id + "/thumb.jpg"}
		t["cost"] = "0.6000" // the quote stays beside the charge (Task in the public contract)
		t["usage"] = map[string]any{"output_seconds": 5}
		t["started_at"], t["completed_at"] = 1797000003, 1797000071
	case "failed":
		t["error"] = map[string]any{"type": "content_error", "code": "content_rejected", "message": "The content was rejected."}
		t["cost"] = "0.0000"
		t["completed_at"] = 1797000010
	case "canceled":
		t["cost"] = "0.0000"
		t["completed_at"] = 1797000010
	}
	return t
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.requests = append(f.requests, recorded{Method: r.Method, Path: r.URL.Path, Header: r.Header.Clone(), Body: body})
	f.mu.Unlock()

	// Result files and uploads are unauthenticated (signed URLs).
	if strings.HasPrefix(r.URL.Path, "/cdn/") {
		f.serveFile(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/upload/") {
		if r.Header.Get("Authorization") != "" {
			f.t.Error("the key reached the upload URL")
		}
		f.mu.Lock()
		f.files[strings.TrimPrefix(r.URL.Path, "/upload/")] = body
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		return
	}
	authed := r.Header.Get("Authorization") == "Bearer "+testKey
	public := r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/models")
	if !authed && (!public || r.Header.Get("Authorization") != "") {
		apiErr(w, 401, "authentication_error", "invalid_api_key", "The API key is invalid.")
		return
	}
	switch {
	case r.URL.Path == "/v1/models":
		writeJSON(w, 200, map[string]any{"object": "list", "data": []any{chatModel, f.video(), imageModel, upscaleModel}})
	case r.URL.Path == "/v1/models/clip-1":
		writeJSON(w, 200, withDetail(f.video(), videoSchema, f.description))
	case r.URL.Path == "/v1/models/img-up":
		writeJSON(w, 200, withDetail(upscaleModel, map[string]any{"type": "object", "required": []string{"image_url"},
			"properties": map[string]any{"image_url": map[string]any{"type": "string", "x-ui": "image-upload"}, "scale": map[string]any{"type": "number", "minimum": 1, "maximum": 8}}}, "Upscale."))
	case r.URL.Path == "/v1/models/mesh-1":
		writeJSON(w, 200, withDetail(meshModel, map[string]any{"type": "object", "required": []string{"model_url"},
			"properties": map[string]any{"model_url": map[string]any{"type": "string", "x-ui": "3d-upload"}}}, "3D models."))
	case r.URL.Path == "/v1/models/pic-1":
		writeJSON(w, 200, withDetail(imageModel, map[string]any{"type": "object", "required": []string{"prompt"},
			"properties": map[string]any{"prompt": map[string]any{"type": "string"}, "response_format": map[string]any{"type": "string", "enum": []string{"url", "b64_json"}}}}, "Pictures."))
	case r.URL.Path == "/v1/models/vec-1":
		vec := audioModel("vec-1", "/v1/embeddings")
		vec["modality"], vec["task_types"] = "embedding", []string{"embedding"}
		writeJSON(w, 200, withDetail(vec, map[string]any{"type": "object"}, "Vectors."))
	case r.URL.Path == "/v1/embeddings":
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		if priced(w, req, "0.0002") {
			return
		}
		texts, isList := req["input"].([]any)
		if one, isText := req["input"].(string); isText {
			texts = []any{one}
		} else if !isList {
			apiErr(w, 400, "invalid_request_error", "invalid_parameter", "bad embeddings body")
			return
		}
		dims := 3
		if d, ok := req["dimensions"].(float64); ok {
			dims = int(d)
		}
		data := make([]any, len(texts))
		for i := range texts {
			data[i] = map[string]any{"object": "embedding", "index": i, "embedding": make([]float64, dims)}
		}
		w.Header().Set("X-Request-Id", "req_embed")
		writeJSON(w, 200, map[string]any{"object": "list", "model": "vec-1", "data": data,
			"usage": map[string]any{"prompt_tokens": 2 * len(texts), "total_tokens": 2 * len(texts), "cost": "0.0001", "currency": "USD"}})
	case r.URL.Path == "/v1/models/voice-1":
		writeJSON(w, 200, withDetail(audioModel("voice-1", "/v1/audio/speech"), map[string]any{"type": "object", "required": []string{"input", "voice"},
			"properties": map[string]any{"input": map[string]any{"type": "string"}, "voice": map[string]any{"type": "string", "enum": []string{"alloy", "ember"}},
				"response_format": map[string]any{"type": "string", "enum": []string{"mp3", "wav"}}}}, "Speech."))
	case r.URL.Path == "/v1/models/ears-1":
		writeJSON(w, 200, withDetail(audioModel("ears-1", "/v1/audio/transcriptions"), map[string]any{"type": "object", "required": []string{"file"},
			"properties": map[string]any{"file": map[string]any{"type": "string", "format": "binary"}, "language": map[string]any{"type": "string"}}}, "Ears."))
	case r.URL.Path == "/v1/audio/speech":
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		if priced(w, req, "0.0030") {
			return
		}
		if req["input"] != "hello world" || req["voice"] != "ember" {
			apiErr(w, 400, "invalid_request_error", "invalid_parameter", "bad speech body")
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("X-Cost", "0.0030")
		w.Header().Set("X-Request-Id", "req_speech")
		_, _ = w.Write([]byte("ID3-audio-bytes"))
	case r.URL.Path == "/v1/audio/transcriptions":
		r.Body = io.NopCloser(bytes.NewReader(body))
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			apiErr(w, 400, "invalid_request_error", "invalid_parameter", err.Error())
			return
		}
		if priced(w, map[string]any{"max_cost_estimate": r.FormValue("max_cost_estimate"), "dry_run": r.FormValue("dry_run") == "true"}, "0.0010") {
			return
		}
		f, hdr, err := r.FormFile("file")
		if err != nil || r.FormValue("model") != "ears-1" || r.FormValue("language") != "en" {
			apiErr(w, 400, "invalid_request_error", "missing_parameter", "file")
			return
		}
		data, _ := io.ReadAll(f)
		writeJSON(w, 200, map[string]any{"text": "heard " + hdr.Filename + " " + strconv.Itoa(len(data)), "language": "en", "duration": 1.5,
			"usage": map[string]any{"audio_minutes": 0.025}, "cost": "0.0010", "currency": "USD"})
	case r.URL.Path == "/v1/models/talk-1":
		writeJSON(w, 200, withDetail(chatModel, map[string]any{"type": "object"}, "Talks."))
	case r.URL.Path == "/v1/models/old-1", r.URL.Path == "/v1/models/gone-1":
		// Retired within the last 90 days: old-1 names its replacement, gone-1 has none.
		message, replacement := "The model gone-1 was retired on 2027-03-01.", any(nil)
		if r.URL.Path == "/v1/models/old-1" {
			message, replacement = "The model old-1 was retired on 2027-03-01. Use talk-1 instead.", "talk-1"
		}
		w.Header().Set("X-Request-Id", "req_test")
		writeJSON(w, 404, map[string]any{"error": map[string]any{"type": "not_found_error", "code": "model_retired",
			"message": message, "request_id": "req_test", "details": map[string]any{"retired_at": 1803859200, "replacement": replacement}}})
	case strings.HasPrefix(r.URL.Path, "/v1/models/"):
		apiErr(w, 404, "not_found_error", "model_not_found", "The model does not exist.")
	case r.URL.Path == "/v1/account":
		writeJSON(w, 200, map[string]any{"object": "account", "id": "acct_test", "status": "active", "balance": "48.6045", "available": "47.2090", "currency": "USD",
			"concurrency": map[string]any{"spend_28d": "151.3955", "window_days": 28, "downgrade_at": nil,
				"categories": []any{
					pool("text", 3, 200, 0, 500), pool("image", 0, 30, 0, 100), pool("video", 5, 5, 2, 20), pool("audio", 0, 30, 0, 100), pool("embedding", 0, 200, 0, 500),
				},
				"models": []any{map[string]any{"model": "clip-1", "category": "video", "limit": 0, "in_use": 0, "queued": 0, "next_tier": nil, "downgrade_to": nil}}},
			"limits": map[string]any{"monthly_spend_limit": nil, "month_spend": "51.3955"},
			"key": map[string]any{"id": "key_test", "name": "Laptop", "kind": "user", "scopes": []string{"all"}, "daily_limit": nil,
				"monthly_limit": "200.0000", "day_spend": "1.3955", "month_spend": "51.3955", "concurrency_limit": nil}})
	case r.URL.Path == "/v1/files" && r.Method == http.MethodPost:
		var fc map[string]any
		_ = json.Unmarshal(body, &fc)
		if fc["purpose"] == "library" {
			if f.createLibraryFile(w, fc) {
				return
			}
		}
		f.mu.Lock()
		f.fileSeq++
		id := "file_" + strconv.Itoa(f.fileSeq)
		if fc["purpose"] == "library" {
			tags := fc["tags"]
			if tags == nil {
				tags = []any{}
			}
			folder, _ := fc["folder"].(string)
			f.library[id] = map[string]any{"id": id, "object": "file", "filename": fc["filename"], "content_type": fc["content_type"], "size": fc["size"],
				"created_at": 1797000000 + f.fileSeq, "expires_at": nil, "purpose": "library", "folder": folder, "tags": tags, "sha256": fc["sha256"]}
			f.libOrder = append(f.libOrder, id)
		}
		f.mu.Unlock()
		writeJSON(w, 200, map[string]any{"id": id, "object": "file", "filename": fc["filename"], "status": "pending", "url": nil,
			"upload": map[string]any{"url": f.srv.URL + "/upload/" + id, "method": "PUT", "headers": map[string]string{"Content-Type": fmt.Sprint(fc["content_type"])}}})
	case r.URL.Path == "/v1/files/enable" && r.Method == http.MethodPost:
		f.mu.Lock()
		minPaid, paid := f.libraryAmounts()
		if f.libraryClosed && paid < minPaid {
			f.mu.Unlock()
			writeJSON(w, 400, map[string]any{"error": map[string]any{"type": "invalid_request_error", "code": "invalid_parameter",
				"message":    fmt.Sprintf("The asset library opens once the account has paid $%.4f in total; it has paid $%.4f so far.", minPaid, paid),
				"request_id": "req_err000000000000000000000003"}})
			return
		}
		f.libraryClosed = false
		f.mu.Unlock()
		writeJSON(w, 200, map[string]any{"object": "file.usage", "bytes_used": 0, "bytes_limit": 1000, "files": 0, "enabled": true, "enabled_at": 1797000000,
			"min_paid": fmt.Sprintf("%.4f", minPaid), "paid": fmt.Sprintf("%.4f", paid), "eligible": true, "folders": []any{}})
	case r.URL.Path == "/v1/files/usage":
		f.mu.Lock()
		var used, n int64
		folders := map[string][2]int64{}
		var paths []string
		for _, id := range f.libOrder {
			e := f.library[id]
			size := int64(e["size"].(float64))
			folder := e["folder"].(string)
			if _, ok := folders[folder]; !ok {
				paths = append(paths, folder)
			}
			folders[folder] = [2]int64{folders[folder][0] + 1, folders[folder][1] + size}
			used, n = used+size, n+1
		}
		minPaid, paid := f.libraryAmounts()
		closed := f.libraryClosed
		f.mu.Unlock()
		var enabledAt any
		if !closed {
			enabledAt = 1797000000
		}
		sort.Strings(paths)
		list := []any{}
		for _, p := range paths {
			list = append(list, map[string]any{"path": p, "files": folders[p][0], "bytes": folders[p][1]})
		}
		writeJSON(w, 200, map[string]any{"object": "file.usage", "bytes_used": used, "bytes_limit": 1000, "files": n, "enabled": !closed, "enabled_at": enabledAt,
			"min_paid": fmt.Sprintf("%.4f", minPaid), "paid": fmt.Sprintf("%.4f", paid), "eligible": !closed || paid >= minPaid, "folders": list})
	case r.URL.Path == "/v1/files" && r.Method == http.MethodGet:
		f.listLibrary(w, r)
	case strings.HasPrefix(r.URL.Path, "/v1/files/file_") && f.libraryFile(w, r, body):
	case strings.HasPrefix(r.URL.Path, "/v1/files/file_"):
		id := strings.TrimPrefix(r.URL.Path, "/v1/files/")
		f.mu.Lock()
		data, ok := f.files[id]
		gone := f.goneFiles[id]
		f.mu.Unlock()
		if !ok || gone {
			apiErr(w, 404, "not_found_error", "resource_not_found", "The resource does not exist.")
			return
		}
		// Uploads live a day from the harness clock.
		writeJSON(w, 200, map[string]any{"id": id, "object": "file", "status": "ready", "size": len(data),
			"url": "https://api.test/v1/files/" + id, "created_at": 1797000100, "expires_at": 1797000100 + 86400})
	case r.URL.Path == "/v1/tasks" && r.Method == http.MethodPost:
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		if priced(w, req, "0.6000") {
			return
		}
		if f.queueFull {
			w.Header().Set("Retry-After", "90")
			writeJSON(w, 429, map[string]any{"error": map[string]any{"type": "rate_limit_error", "code": "queue_full",
				"message": "Too many tasks are already queued. Retry later or cancel queued tasks.", "request_id": "req_err000000000000000000000002",
				"details": map[string]any{"limit": 5, "in_use": 5, "category": "video", "model": nil, "queued": 100, "queue_limit": 100}}})
			return
		}
		id := "task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA"
		f.mu.Lock()
		f.taskBodies[id] = req
		f.mu.Unlock()
		created := f.task(id, "queued", 0)
		created["queued_at"] = nil // a free slot: it starts at once
		writeJSON(w, 200, created)
	case r.URL.Path == "/v1/tasks" && r.Method == http.MethodGet:
		writeJSON(w, 200, map[string]any{"object": "list", "data": []any{
			f.task("task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VA", "succeeded", 100), f.task("task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VB", "processing", 42),
			queuedAt(f.task("task_01JF8ZQ3K6T9W2X4Y5Q7R8S0VE", "queued", 0), 3),
		}, "next_cursor": nil})
	case strings.HasSuffix(r.URL.Path, "/cancel"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/tasks/"), "/cancel")
		f.mu.Lock()
		fixed := f.fixed[id]
		f.mu.Unlock()
		if fixed != nil {
			if fixed["status"] == "canceled" {
				writeJSON(w, 200, fixed)
				return
			}
			apiErr(w, 409, "conflict_error", "task_not_cancellable", "This task has already started or finished and can no longer be canceled.")
			return
		}
		f.mu.Lock()
		started := f.started[id]
		if !started {
			f.canceled[id] = true
		}
		f.mu.Unlock()
		if started {
			apiErr(w, 409, "conflict_error", "task_not_cancellable", "This task has already started or finished and can no longer be canceled.")
			return
		}
		canceled := f.task(id, "canceled", 0)
		canceled["queued_at"] = 1797000000
		writeJSON(w, 200, canceled)
	case strings.HasPrefix(r.URL.Path, "/v1/tasks/"):
		id := strings.TrimPrefix(r.URL.Path, "/v1/tasks/")
		if !strings.HasPrefix(id, "task_") {
			apiErr(w, 404, "not_found_error", "resource_not_found", "The resource does not exist.")
			return
		}
		f.mu.Lock()
		fixed := f.fixed[id]
		f.taskPolls[id]++
		n := f.taskPolls[id]
		failing := f.failTask
		hook := f.onPoll
		queued := f.queuedPolls
		f.mu.Unlock()
		if hook != nil {
			hook()
		}
		if f.failPoll != nil && f.failPoll(w, n) {
			return
		}
		switch {
		case fixed != nil:
			writeJSON(w, 200, fixed)
		case n <= queued:
			t := f.task(id, "queued", 0)
			t["queue_position"] = queued - n + 1
			writeJSON(w, 200, t)
		case n < queued+2:
			writeJSON(w, 200, f.task(id, "processing", 40))
		case failing:
			writeJSON(w, 200, f.task(id, "failed", 0))
		default:
			writeJSON(w, 200, f.task(id, "succeeded", 100))
		}
	case r.URL.Path == "/v1/images/generations":
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		if priced(w, req, "0.0240") {
			return
		}
		if req["response_format"] == "b64_json" {
			inline := f.inlineImage
			if inline == "" {
				inline = "iVBORw0KGgo=" // a PNG signature
			}
			writeJSON(w, 200, map[string]any{"created": 1797000000, "data": []any{map[string]any{"b64_json": inline}}, "cost": "0.0240", "currency": "USD"})
			return
		}
		writeJSON(w, 200, map[string]any{"created": 1797000000, "data": []any{map[string]any{"url": f.srv.URL + "/cdn/img/one.png"}}, "cost": "0.0240", "currency": "USD"})
	case r.URL.Path == "/v1/chat/completions":
		f.serveChat(w, body)
	default:
		apiErr(w, 404, "not_found_error", "resource_not_found", "The resource does not exist.")
	}
}

// queuedAt sets a queued task's place in the queue.
// libraryAmounts are the library's opening condition and what the account has paid (f.mu held).
func (f *fakeAPI) libraryAmounts() (minPaid, paid float64) {
	minPaid, _ = strconv.ParseFloat(f.libraryMinPaid, 64)
	paid, _ = strconv.ParseFloat(f.libraryPaid, 64)
	return minPaid, paid
}

// createLibraryFile answers a library upload that needs no new file: a full library, or bytes the
// library already holds (that file, ready, without upload instructions).
func (f *fakeAPI) createLibraryFile(w http.ResponseWriter, fc map[string]any) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.libraryClosed {
		writeJSON(w, 400, map[string]any{"error": map[string]any{"type": "invalid_request_error", "code": "invalid_parameter",
			"message": "The asset library is not open for this account. Open it first: in the console under Library, or with POST /v1/files/enable.",
			"param":   "purpose", "request_id": "req_err000000000000000000000002"}})
		return true
	}
	if f.libraryFull {
		writeJSON(w, 400, map[string]any{"error": map[string]any{"type": "invalid_request_error", "code": "invalid_parameter",
			"message": "The asset library has no room for this file.", "param": "size", "request_id": "req_err000000000000000000000001"}})
		return true
	}
	for _, id := range f.libOrder {
		if e := f.library[id]; e["sha256"] == fc["sha256"] {
			writeJSON(w, 200, f.libraryView(e))
			return true
		}
	}
	return false
}

// libraryView is a library file as the API shows it: ready once its bytes arrived.
func (f *fakeAPI) libraryView(e map[string]any) map[string]any {
	out := map[string]any{"status": "pending", "url": nil}
	for k, v := range e {
		out[k] = v
	}
	if _, ok := f.files[e["id"].(string)]; ok {
		out["status"], out["url"] = "ready", "https://api.test/v1/files/"+e["id"].(string)
	}
	return out
}

func (f *fakeAPI) listLibrary(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	data := []any{}
	for i := len(f.libOrder) - 1; i >= 0; i-- { // newest first
		e := f.library[f.libOrder[i]]
		folder := e["folder"].(string)
		if q.Has("folder") && folder != q.Get("folder") && (q.Get("recursive") != "true" || !strings.HasPrefix(folder, q.Get("folder")+"/")) {
			continue
		}
		if t := q.Get("type"); t != "" && !strings.HasPrefix(fmt.Sprint(e["content_type"]), t+"/") {
			continue
		}
		if t := q.Get("tag"); t != "" && !strings.Contains(fmt.Sprint(e["tags"]), t) {
			continue
		}
		if t := q.Get("q"); t != "" && !strings.Contains(strings.ToLower(fmt.Sprint(e["filename"])), strings.ToLower(t)) {
			continue
		}
		data = append(data, f.libraryView(e))
	}
	// Pages of --limit; the cursor is the number of files already served.
	start, _ := strconv.Atoi(q.Get("cursor"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	var next any
	if start > len(data) {
		start = len(data)
	}
	data = data[start:]
	if limit > 0 && len(data) > limit {
		data, next = data[:limit], strconv.Itoa(start+limit)
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": data, "next_cursor": next})
}

// libraryFile serves /v1/files/{id}[/content] for a file of the library; false for any other file.
func (f *fakeAPI) libraryFile(w http.ResponseWriter, r *http.Request, body []byte) bool {
	id, content := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/v1/files/"), "/content")
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.library[id]
	if !ok {
		return false
	}
	switch {
	case content:
		w.Header().Set("Location", f.srv.URL+"/cdn/library/"+id)
		w.WriteHeader(http.StatusFound)
	case r.Method == http.MethodPatch:
		var u map[string]any
		_ = json.Unmarshal(body, &u)
		for k, v := range u {
			e[k] = v
		}
		writeJSON(w, 200, f.libraryView(e))
	case r.Method == http.MethodDelete:
		delete(f.library, id)
		delete(f.files, id)
		for i, x := range f.libOrder {
			if x == id {
				f.libOrder = append(f.libOrder[:i], f.libOrder[i+1:]...)
				break
			}
		}
		writeJSON(w, 200, map[string]any{"id": id, "object": "file.deleted", "deleted": true})
	default:
		writeJSON(w, 200, f.libraryView(e))
	}
	return true
}

func queuedAt(t map[string]any, position int) map[string]any {
	t["queue_position"] = position
	return t
}

// pool is one category pool of GET /v1/account.
func pool(category string, inUse, limit, queued, next int) map[string]any {
	return map[string]any{"category": category, "limit": limit, "in_use": inUse, "queued": queued,
		"next_tier": map[string]any{"min_spend": "500.0000", "concurrency": next, "remaining": "348.6045"}, "downgrade_to": nil}
}

func (f *fakeAPI) serveChat(w http.ResponseWriter, body []byte) {
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	if f.unavailable {
		w.Header().Set("Retry-After", "1")
		writeJSON(w, 429, map[string]any{"error": map[string]any{"type": "rate_limit_error", "code": "concurrency_limit_exceeded",
			"message": "Too many requests are in progress for this account.", "request_id": "req_err000000000000000000000003",
			"details": map[string]any{"limit": 0, "in_use": 0, "category": "text", "model": "talk-1"}}})
		return
	}
	if f.keyLimit != nil {
		// As the gateway answers a key at its own limit: the key's figures, no pool, no X-Concurrency-*
		// (Retry-After 1 s, not the gateway's 5 s, to keep the CLI's retries short).
		w.Header().Set("Retry-After", "1")
		writeJSON(w, 429, map[string]any{"error": map[string]any{"type": "rate_limit_error", "code": "concurrency_limit_exceeded",
			"message": "Too many requests are in progress for this API key.", "request_id": "req_err000000000000000000000004",
			"details": map[string]any{"limit": *f.keyLimit, "in_use": *f.keyLimit}}})
		return
	}
	if req["model"] == "broke" {
		apiErr(w, 402, "billing_error", "insufficient_balance", "Insufficient balance.")
		return
	}
	if priced(w, req, "0.0075") {
		return
	}
	// With a max_cost_estimate and no max_tokens the gateway lowers the output limit to what the amount
	// affords, so the stream can end with finish reason "length".
	finish := `"stop"`
	if req["max_cost_estimate"] != nil {
		finish = `"length"`
	}
	if req["stream"] != true {
		writeJSON(w, 200, map[string]any{"id": "req_chat", "object": "chat.completion", "created": 1, "model": req["model"],
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": "Hello there."}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 3, "completion_tokens": 2, "total_tokens": 5, "cost": "0.0001", "currency": "USD"}})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Request-Id", "req_stream")
	for _, piece := range []string{"Hel", "lo ", "\x1b]0;evil\x07there."} {
		b, _ := json.Marshal(piece)
		fmt.Fprintf(w, "data: {\"id\":\"req_stream\",\"choices\":[{\"index\":0,\"delta\":{\"content\":%s},\"finish_reason\":null}]}\n\n", b)
	}
	fmt.Fprintf(w, "data: {\"id\":\"req_stream\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":%s}]}\n\n", finish)
	fmt.Fprint(w, "data: {\"id\":\"req_stream\",\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":3,\"total_tokens\":6,\"cost\":\"0.0001\",\"currency\":\"USD\"}}\n\n")
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func (f *fakeAPI) serveFile(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	gone := f.goneResults
	f.mu.Unlock()
	if gone {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if f.cdn != nil && f.cdn(w, r) {
		return
	}
	content := bytes.Repeat([]byte("v"), 4096)
	if strings.HasSuffix(r.URL.Path, ".jpg") {
		content = bytes.Repeat([]byte("j"), 100)
	}
	w.Header().Set("ETag", `"e1"`)
	start := 0
	if rg := r.Header.Get("Range"); rg != "" && r.Header.Get("If-Range") == `"e1"` {
		start, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
		w.Header().Set("Content-Length", strconv.Itoa(len(content)-start))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	}
	_, _ = w.Write(content[start:])
}

// harness runs the CLI in-process.
type harness struct {
	t      *testing.T
	api    *fakeAPI
	cfgDir string
	env    map[string]string
	stdin  string
	tty    bool
	// stdinTTY makes standard input a terminal too: a person can answer prompts.
	stdinTTY bool
	color    bool
	now      func() time.Time
	ctx      context.Context // the command's context when set (canceled = Ctrl-C)
	patience time.Duration   // how long a wait survives failing polls (0: the CLI's own)
	// transport, when set, carries the CLI's requests (to fail some before they reach the fake).
	transport http.RoundTripper
}

func newHarness(t *testing.T) *harness {
	api := newFakeAPI(t)
	h := &harness{t: t, api: api, cfgDir: t.TempDir(), env: map[string]string{}}
	h.env["VBER_CONFIG_DIR"] = h.cfgDir
	h.env["VBER_NO_KEYRING"] = "1"
	h.env["VBER_BASE_URL"] = api.srv.URL
	return h
}

func (h *harness) loggedIn() *harness {
	h.env["VBER_API_KEY"] = testKey
	return h
}

type result struct {
	code   int
	stdout string
	stderr string
}

func (h *harness) run(args ...string) result {
	h.t.Helper()
	var out, errb bytes.Buffer
	mode := ui.ColorNone
	if h.color {
		mode = ui.ColorTrue
	}
	a := &App{
		Stdin:  strings.NewReader(h.stdin),
		Stdout: &out,
		Stderr: &errb,
		Getenv: func(k string) string { return h.env[k] },
		Term: ui.Terminal{StdinTTY: h.stdinTTY, StdoutTTY: h.tty, StderrTTY: h.tty, Out: ui.Style{Mode: mode}, Err: ui.Style{Mode: mode},
			WidthFunc: func() int { return 120 }},
		Now:          h.clock(),
		PollInterval: 5 * time.Millisecond,
		pollPatience: h.patience,
	}
	if h.transport != nil {
		a.HTTP = &http.Client{Transport: h.transport}
	}
	parent := h.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	code := Execute(ctx, a, args)
	return result{code: code, stdout: out.String(), stderr: errb.String()}
}

func (h *harness) clock() func() time.Time {
	if h.now != nil {
		return h.now
	}
	return func() time.Time { return time.Unix(1797000100, 0) }
}

func writeFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
