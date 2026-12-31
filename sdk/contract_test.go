package vber_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	vber "go.vber.ai/sdk"
)

type specFile struct {
	Schemas map[string]struct {
		Properties map[string]any `json:"properties"`
	} `json:"schemas"`
	Catalog []struct {
		Status int      `json:"status"`
		Type   string   `json:"type"`
		Codes  []string `json:"codes"`
	} `json:"x-error-catalog"`
}

func loadSpec(t *testing.T) specFile {
	t.Helper()
	b, err := os.ReadFile(sharedFile(t, "spec", "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s specFile
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRecordedErrors(t *testing.T) {
	needFixtures(t)
	cases := []struct {
		name   string
		class  error
		status int
		code   string
	}{
		{"error_401", vber.ErrAuthentication, 401, "invalid_api_key"},
		{"error_404_model", vber.ErrNotFound, 404, "model_not_found"},
		{"error_404_model_retired", vber.ErrModelRetired, 404, "model_retired"},
		{"error_404_model_retired_no_replacement", vber.ErrModelRetired, 404, "model_retired"},
		{"error_404_task", vber.ErrNotFound, 404, "resource_not_found"},
		{"error_400", vber.ErrBadRequest, 400, "invalid_parameter"},
		{"error_400_library_full", vber.ErrBadRequest, 400, "invalid_parameter"},
		{"error_400_library_not_open", vber.ErrBadRequest, 400, "invalid_parameter"},
		{"error_400_library_not_eligible", vber.ErrBadRequest, 400, "invalid_parameter"},
		{"error_402_max_cost_estimate", vber.ErrMaxCostEstimateExceeded, 402, "max_cost_estimate_exceeded"},
		{"error_429", vber.ErrRateLimit, 429, "concurrency_limit_exceeded"},
		{"error_429_queue_full", vber.ErrQueueFull, 429, "queue_full"},
		{"error_409_not_cancellable", vber.ErrTaskNotCancellable, 409, "task_not_cancellable"},
		{"error_503", vber.ErrServiceUnavailable, 503, "service_unavailable"},
		{"error_messages_404", vber.ErrNotFound, 404, "model_not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture(t, tc.name)
			s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, f) })
			_, err := newClient(t, s).Account.Get(ctx)
			var apiErr *vber.APIError
			if !errors.As(err, &apiErr) || !errors.Is(err, tc.class) {
				t.Fatalf("%T %v", err, err)
			}
			if apiErr.Status != tc.status || apiErr.Code != tc.code || apiErr.RequestID != f.Headers["X-Request-Id"] {
				t.Fatalf("%+v", apiErr)
			}
		})
	}
}

func TestModelRetired(t *testing.T) {
	needFixtures(t)
	for name, replacement := range map[string]string{"error_404_model_retired": "seedance-2-5", "error_404_model_retired_no_replacement": ""} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t, name)
			s := newServer(t, func(w http.ResponseWriter, r *http.Request, i int) { write(w, f) })
			_, err := newClient(t, s, vber.WithMaxRetries(2)).Tasks.New(ctx, vber.TaskCreateParams{Model: "seedance-1-0-pro-fast"})
			var apiErr *vber.APIError
			if !errors.As(err, &apiErr) || !errors.Is(err, vber.ErrModelRetired) || !errors.Is(err, vber.ErrNotFound) {
				t.Fatalf("%T %v", err, err)
			}
			if s.count() != 1 {
				t.Fatalf("a 404 is not retried: %d calls", s.count())
			}
			d := apiErr.Details
			if d == nil || d.RetiredAt != 1799625600 {
				t.Fatalf("details %+v", d)
			}
			if d.Replacement != replacement {
				t.Fatalf("replacement %q, want %q", d.Replacement, replacement)
			}
		})
	}
	bare := vber.MakeAPIError(404, []byte(`{"error":{"type":"not_found_error","code":"model_retired","message":"m"}}`), nil)
	if !errors.Is(bare, vber.ErrModelRetired) || bare.Details != nil {
		t.Fatalf("without details: %+v", bare)
	}
}

func TestEveryCatalogueCodeMaps(t *testing.T) {
	byStatus := map[int]error{400: vber.ErrBadRequest, 401: vber.ErrAuthentication, 402: vber.ErrBilling, 403: vber.ErrPermissionDenied,
		404: vber.ErrNotFound, 409: vber.ErrConflict, 422: vber.ErrUnprocessable, 429: vber.ErrRateLimit, 500: vber.ErrInternal,
		502: vber.ErrGenerationFailed, 503: vber.ErrServiceUnavailable, 504: vber.ErrGatewayTimeout}
	special := map[string]error{"max_cost_estimate_exceeded": vber.ErrMaxCostEstimateExceeded, "idempotency_key_reused": vber.ErrIdempotencyKeyReused, "content_rejected": vber.ErrContentRejected, "input_unprocessable": vber.ErrInputUnprocessable,
		"task_not_cancellable": vber.ErrTaskNotCancellable, "queue_full": vber.ErrQueueFull, "model_retired": vber.ErrModelRetired}
	n := 0
	for _, row := range loadSpec(t).Catalog {
		for _, code := range row.Codes {
			body := []byte(`{"error":{"type":"` + row.Type + `","code":"` + code + `","message":"m","request_id":"req_x"}}`)
			for _, e := range []error{vber.MakeAPIError(row.Status, body, nil), vber.MakeAPIError(0, body, nil)} {
				if !errors.Is(e, byStatus[row.Status]) {
					t.Errorf("%s: not %v", code, byStatus[row.Status])
				}
				if sp, ok := special[code]; ok && !errors.Is(e, sp) {
					t.Errorf("%s: not %v", code, sp)
				}
				if row.Status >= 500 && !errors.Is(e, vber.ErrServer) {
					t.Errorf("%s: not ErrServer", code)
				}
			}
			n++
		}
	}
	if n != 30 {
		t.Fatalf("catalogue has %d codes, want 30", n)
	}
	if e := vber.MakeAPIError(402, []byte(`{"error":{"code":"new","message":"x"}}`), nil); !errors.Is(e, vber.ErrBilling) {
		t.Fatal("status fallback")
	}
	if e := vber.MakeAPIError(418, []byte("teapot"), nil); e.Message != "teapot" || errors.Is(e, vber.ErrServer) {
		t.Fatalf("%v", e)
	}
}

// jsonFields lists the JSON names a struct type decodes, embedded structs included.
func jsonFields(t reflect.Type, out map[string]bool) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Anonymous && f.Type.Kind() == reflect.Struct {
			jsonFields(f.Type, out)
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name != "" && name != "-" {
			out[name] = true
		}
	}
}

func TestModelsCoverSchemas(t *testing.T) {
	spec := loadSpec(t)
	models := map[string]any{
		"Quote": vber.Quote{}, "TaskError": vber.TaskError{}, "Task": vber.Task{}, "TaskList": vber.TaskList{},
		"ChatCompletion": vber.ChatCompletion{}, "ChatUsage": vber.ChatUsage{}, "ChatCompletionChunk": vber.ChatCompletionChunk{},
		"ChatToolCall": vber.ChatToolCall{}, "EmbeddingsResponse": vber.EmbeddingsResponse{}, "ImagesResponse": vber.ImagesResponse{},
		"TranscriptionResponse": vber.TranscriptionResponse{}, "PriceItem": vber.PriceItem{}, "ModelPricing": vber.ModelPricing{},
		"Model": vber.Model{}, "ModelDetail": vber.ModelDetail{}, "ModelExample": vber.ModelExample{}, "ModelList": vber.ModelList{},
		"Account": vber.Account{}, "ConcurrencyCategoryPool": vber.ConcurrencyPool{}, "ConcurrencyModelPool": vber.ConcurrencyPool{},
		"ConcurrencyNextTier": vber.ConcurrencyNextTier{}, "File": vber.File{}, "Video": vber.Video{}, "VideoList": vber.VideoList{},
		"VideoDeleted": vber.VideoDeleted{}, "TaskEvent": vber.WebhookEvent{}, "ChatMessage": vber.ChatMessage{},
		"TaskCreateRequest": vber.TaskCreateParams{}, "FileCreateRequest": vber.FileCreateParams{}, "VideoCreateRequest": vber.VideoCreateParams{},
		"FileMedia": vber.FileMedia{}, "FileList": vber.FileList{}, "FileDeleted": vber.FileDeleted{}, "FileUsage": vber.FileUsage{},
		"FileUpdateRequest": vber.FileUpdateParams{},
	}
	for schema, v := range models {
		fields := map[string]bool{}
		jsonFields(reflect.TypeOf(v), fields)
		props := spec.Schemas[schema].Properties
		if len(props) == 0 {
			t.Errorf("schema %s missing from the spec", schema)
		}
		for p := range props {
			if p == "dry_run" {
				continue // Quote methods add it
			}
			if !fields[p] {
				t.Errorf("%T lacks %q of %s", v, p, schema)
			}
		}
	}
}

// TestEveryBillableRequestTakesMaxCostEstimate maps every request schema of the contract that takes
// max_cost_estimate to the params type the SDK sends it with: a new billable operation fails here until its
// params carry MaxCostEstimate.
func TestEveryBillableRequestTakesMaxCostEstimate(t *testing.T) {
	params := map[string]any{
		"ChatCompletionRequest": vber.ChatCompletionParams{}, "EmbeddingsRequest": vber.EmbeddingParams{},
		"ImageGenerationRequest": vber.ImageGenerateParams{}, "ImageEditRequest": vber.ImageEditParams{},
		"ImageEditMultipartRequest": vber.ImageEditParams{}, "SpeechRequest": vber.SpeechParams{},
		"TranscriptionRequest": vber.TranscriptionParams{}, "TaskCreateRequest": vber.TaskCreateParams{},
		"MessageCreateRequest": vber.MessageParams{}, "ResponseCreateRequest": vber.ResponseParams{},
		"VideoCreateRequest": vber.VideoCreateParams{}, "VideoCreateMultipartRequest": vber.VideoCreateParams{},
		// POST /v1/videos/generations is an alias of POST /v1/tasks; the SDK sends Tasks.New.
		"VideoGenerationRequest": vber.TaskCreateParams{},
	}
	for name, schema := range loadSpec(t).Schemas {
		if _, ok := schema.Properties["max_cost_estimate"]; !ok || !strings.HasSuffix(name, "Request") {
			continue
		}
		p, ok := params[name]
		if !ok {
			t.Errorf("request schema %s takes max_cost_estimate: map it to its params type", name)
			continue
		}
		f, ok := reflect.TypeOf(p).FieldByName("MaxCostEstimate")
		if !ok || f.Type.Kind() != reflect.String {
			t.Errorf("%T lacks MaxCostEstimate (%s)", p, name)
		}
		delete(params, name)
	}
	for name := range params {
		t.Errorf("%s no longer takes max_cost_estimate", name)
	}
}
