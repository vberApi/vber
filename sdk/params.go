package vber

import (
	"encoding/json"
	"io"
)

// Extra carries further top-level body members, e.g. model parameters of the model input_schema.
// They are merged into the JSON body; a named field of the params struct wins on a clash.
type Extra = map[string]any

// marshalWithExtra marshals v (a params struct without its Extra field) and merges extra into it.
func marshalWithExtra(v any, extra Extra) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil || len(extra) == 0 {
		return b, err
	}
	var m map[string]json.RawMessage // the members as encoded: an integer above 2^53 stays exact
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for k, x := range extra {
		if _, taken := m[k]; taken {
			continue
		}
		if m[k], err = json.Marshal(x); err != nil {
			return nil, err
		}
	}
	return json.Marshal(m)
}

// Ptr returns a pointer to v, for the optional fields of params structs.
func Ptr[T any](v T) *T { return &v }

// ChatCompletionParams is the body of a chat completion.
type ChatCompletionParams struct {
	Model               string        `json:"model"`
	Messages            []ChatMessage `json:"messages"`
	MaxTokens           *int          `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int          `json:"max_completion_tokens,omitempty"`
	Temperature         *float64      `json:"temperature,omitempty"`
	TopP                *float64      `json:"top_p,omitempty"`
	PresencePenalty     *float64      `json:"presence_penalty,omitempty"`
	FrequencyPenalty    *float64      `json:"frequency_penalty,omitempty"`
	Stop                any           `json:"stop,omitempty"`
	Seed                *int64        `json:"seed,omitempty"`
	Tools               []any         `json:"tools,omitempty"`
	ToolChoice          any           `json:"tool_choice,omitempty"`
	ParallelToolCalls   *bool         `json:"parallel_tool_calls,omitempty"`
	ResponseFormat      any           `json:"response_format,omitempty"`
	ReasoningEffort     string        `json:"reasoning_effort,omitempty"`
	User                string        `json:"user,omitempty"`
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money `json:"max_cost_estimate,omitempty"`
	Extra           Extra `json:"-"`
}

// MarshalJSON merges Extra.
func (p ChatCompletionParams) MarshalJSON() ([]byte, error) {
	type plain ChatCompletionParams
	return marshalWithExtra(plain(p), p.Extra)
}

// EmbeddingParams is the body of an embeddings request. Input is a string or []string.
type EmbeddingParams struct {
	Model          string `json:"model"`
	Input          any    `json:"input"`
	EncodingFormat string `json:"encoding_format,omitempty"`
	Dimensions     *int   `json:"dimensions,omitempty"`
	User           string `json:"user,omitempty"`
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money `json:"max_cost_estimate,omitempty"`
	Extra           Extra `json:"-"`
}

func (p EmbeddingParams) MarshalJSON() ([]byte, error) {
	type plain EmbeddingParams
	return marshalWithExtra(plain(p), p.Extra)
}

// ImageGenerateParams is the body of an image generation.
type ImageGenerateParams struct {
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	N              *int   `json:"n,omitempty"`
	Size           string `json:"size,omitempty"`
	ResponseFormat string `json:"response_format,omitempty"`
	User           string `json:"user,omitempty"`
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money `json:"max_cost_estimate,omitempty"`
	Extra           Extra `json:"-"`
}

func (p ImageGenerateParams) MarshalJSON() ([]byte, error) {
	type plain ImageGenerateParams
	return marshalWithExtra(plain(p), p.Extra)
}

// FileData is binary input sent as a multipart part.
type FileData struct {
	Filename    string
	ContentType string
	Reader      io.Reader
}

// ImageEditParams: Image/Mask as URLs (HTTPS, data: or a file URL) are sent as JSON; ImageFiles /
// MaskFile as multipart.
type ImageEditParams struct {
	Model          string
	Prompt         string
	Image          []string
	ImageFiles     []FileData
	Mask           string
	MaskFile       *FileData
	N              *int
	Size           string
	ResponseFormat string
	User           string
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money
	Extra           Extra
}

// SpeechParams is the body of a speech synthesis.
type SpeechParams struct {
	Model          string   `json:"model"`
	Input          string   `json:"input"`
	Voice          string   `json:"voice"`
	ResponseFormat string   `json:"response_format,omitempty"`
	Speed          *float64 `json:"speed,omitempty"`
	User           string   `json:"user,omitempty"`
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money `json:"max_cost_estimate,omitempty"`
	Extra           Extra `json:"-"`
}

func (p SpeechParams) MarshalJSON() ([]byte, error) {
	type plain SpeechParams
	return marshalWithExtra(plain(p), p.Extra)
}

// TranscriptionParams is a multipart transcription request.
type TranscriptionParams struct {
	File           FileData
	Model          string
	Language       string
	Prompt         string
	ResponseFormat string
	Temperature    *float64
	User           string
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money
	Extra           Extra
}

// TaskCreateParams is the body of POST /v1/tasks. Input is validated against the model input_schema.
type TaskCreateParams struct {
	Model      string            `json:"model"`
	Input      map[string]any    `json:"input"`
	WebhookURL string            `json:"webhook_url,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	User       string            `json:"user,omitempty"`
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money `json:"max_cost_estimate,omitempty"`
	Extra           Extra `json:"-"`
}

func (p TaskCreateParams) MarshalJSON() ([]byte, error) {
	type plain TaskCreateParams
	return marshalWithExtra(plain(p), p.Extra)
}

// TaskListParams filters GET /v1/tasks.
type TaskListParams struct {
	Limit         int
	Cursor        string
	Status        TaskStatus
	Model         string
	CreatedAfter  int64
	CreatedBefore int64
}

// VideoCreateParams is the OpenAI Videos request. InputReference is a URL string or a reference
// object ({"file_id": ...}); InputReferenceFile sends image bytes as multipart.
type VideoCreateParams struct {
	Model              string            `json:"model"`
	Prompt             string            `json:"prompt,omitempty"`
	Seconds            string            `json:"seconds,omitempty"`
	Size               string            `json:"size,omitempty"`
	InputReference     any               `json:"input_reference,omitempty"`
	InputReferenceFile *FileData         `json:"-"`
	WebhookURL         string            `json:"webhook_url,omitempty"`
	Metadata           map[string]string `json:"metadata,omitempty"`
	User               string            `json:"user,omitempty"`
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money `json:"max_cost_estimate,omitempty"`
	Extra           Extra `json:"-"`
}

func (p VideoCreateParams) MarshalJSON() ([]byte, error) {
	type plain VideoCreateParams
	return marshalWithExtra(plain(p), p.Extra)
}

// VideoListParams pages GET /v1/videos.
type VideoListParams struct {
	After string
	Limit int
	Order string
}

// MessageParams is an Anthropic Messages request.
type MessageParams struct {
	Model         string           `json:"model"`
	MaxTokens     int              `json:"max_tokens"`
	Messages      []map[string]any `json:"messages"`
	System        any              `json:"system,omitempty"`
	Temperature   *float64         `json:"temperature,omitempty"`
	TopP          *float64         `json:"top_p,omitempty"`
	TopK          *int             `json:"top_k,omitempty"`
	StopSequences []string         `json:"stop_sequences,omitempty"`
	Tools         []any            `json:"tools,omitempty"`
	ToolChoice    any              `json:"tool_choice,omitempty"`
	Metadata      map[string]any   `json:"metadata,omitempty"`
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money `json:"max_cost_estimate,omitempty"`
	Extra           Extra `json:"-"`
}

func (p MessageParams) MarshalJSON() ([]byte, error) {
	type plain MessageParams
	return marshalWithExtra(plain(p), p.Extra)
}

// ResponseParams is an OpenAI Responses request (stateless). Input is a string or input items.
type ResponseParams struct {
	Model           string            `json:"model"`
	Input           any               `json:"input"`
	Instructions    string            `json:"instructions,omitempty"`
	MaxOutputTokens *int              `json:"max_output_tokens,omitempty"`
	Temperature     *float64          `json:"temperature,omitempty"`
	TopP            *float64          `json:"top_p,omitempty"`
	Tools           []any             `json:"tools,omitempty"`
	ToolChoice      any               `json:"tool_choice,omitempty"`
	Text            map[string]any    `json:"text,omitempty"`
	Reasoning       map[string]any    `json:"reasoning,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	User            string            `json:"user,omitempty"`
	// MaxCostEstimate limits the cost estimate in USD, e.g. "0.5000": a larger conservative estimate fails with
	// ErrMaxCostEstimateExceeded before any work. The charge follows actual usage and can be above it. Empty: no limit.
	MaxCostEstimate Money `json:"max_cost_estimate,omitempty"`
	Extra           Extra `json:"-"`
}

func (p ResponseParams) MarshalJSON() ([]byte, error) {
	type plain ResponseParams
	return marshalWithExtra(plain(p), p.Extra)
}

// File purposes.
const (
	// FilePurposeInput is a one-off input that expires (the default).
	FilePurposeInput = "input"
	// FilePurposeLibrary keeps the file in the asset library until it is deleted.
	FilePurposeLibrary = "library"
)

// FileCreateParams registers an upload. Purpose FilePurposeLibrary needs SHA256; Folder (segments
// separated by "/"; empty: the top level) and Tags are for library files only.
type FileCreateParams struct {
	Filename    string   `json:"filename"`
	ContentType string   `json:"content_type"`
	Size        int64    `json:"size"`
	SHA256      string   `json:"sha256,omitempty"`
	Purpose     string   `json:"purpose,omitempty"`
	Folder      string   `json:"folder,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// FileUploadParams is one Files.UploadWith call. Purpose, Folder and Tags as in FileCreateParams.
type FileUploadParams struct {
	Filename string
	// ContentType is the MIME type, e.g. image/png.
	ContentType string
	Data        []byte
	Purpose     string
	Folder      string
	Tags        []string
}

// FileListParams filters GET /v1/files.
type FileListParams struct {
	Cursor string
	Limit  int
	// Folder lists only the files in this folder (Ptr("") is the top level); nil: every folder.
	Folder *string
	// Recursive, with Folder, includes the folders below it.
	Recursive bool
	// Type is "image", "video", "audio", "3d" or "document".
	Type string
	Tag  string
	// Q keeps the files whose name contains this text.
	Q string
}

// FileUpdateParams changes a library file; only the members that are set are sent.
type FileUpdateParams struct {
	// Filename renames the file; empty: unchanged.
	Filename string `json:"filename,omitempty"`
	// Folder moves the file (Ptr("") moves it to the top level); nil: unchanged.
	Folder *string `json:"folder,omitempty"`
	// Tags replaces the tags (an empty, non-nil slice clears them); nil: unchanged.
	Tags []string `json:"tags,omitempty"`
}

func (p FileUpdateParams) MarshalJSON() ([]byte, error) {
	m := map[string]any{}
	if p.Filename != "" {
		m["filename"] = p.Filename
	}
	if p.Folder != nil {
		m["folder"] = *p.Folder
	}
	if p.Tags != nil {
		m["tags"] = p.Tags
	}
	return json.Marshal(m)
}

// ModelListParams filters GET /v1/models.
type ModelListParams struct {
	Modality string
	TaskType string
	Locale   string
}
