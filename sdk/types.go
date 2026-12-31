package vber

import (
	"encoding/json"
	"net/http"
)

// Money is a USD amount as a decimal string with exactly 4 places ("0.2351"). Never a float; use
// ToNanoUSD to sum amounts exactly.
type Money = string

// RateLimit is the abuse-protection budget of the current window (X-RateLimit-*).
type RateLimit struct {
	Limit     int
	Remaining int
	Reset     int
}

// ConcurrencySlots is what X-Concurrency-Limit and X-Concurrency-Remaining report on a synchronous
// generation response.
type ConcurrencySlots struct {
	// Limit of the concurrency pool the request counted in.
	Limit int
	// Remaining is how many more requests you can start now: the pool's free slots once this request
	// was admitted, or fewer when the API key's own concurrency limit leaves fewer.
	Remaining int
}

// ResponseMeta holds the transport facts of a response.
type ResponseMeta struct {
	StatusCode int
	// RequestID (X-Request-Id): quote it in support requests.
	RequestID string
	// Cost (X-Cost): the final charge of a billable call, when sent.
	Cost Money
	// RateLimit is nil when the headers are absent.
	RateLimit *RateLimit
	// Concurrency is the pool of a synchronous generation response; nil when the pool is unlimited
	// or the call is not one. Never set on an error: a refusal by the API key's own limit carries no
	// X-Concurrency-* headers.
	Concurrency *ConcurrencySlots
	// IdempotencyKey the SDK sent (POST only).
	IdempotencyKey string
	Header         http.Header
}

// apiResponse is embedded in every response type: Meta() and RawJSON().
type apiResponse struct {
	meta ResponseMeta
	raw  json.RawMessage
}

// Meta returns the response's transport facts (request id, X-Cost, rate limit).
func (r *apiResponse) Meta() ResponseMeta { return r.meta }

// RawJSON returns the JSON exactly as the API sent it (fields this SDK version does not model included).
func (r *apiResponse) RawJSON() json.RawMessage { return r.raw }

func (r *apiResponse) setResponse(m ResponseMeta, raw []byte) {
	r.meta = m
	r.raw = append(json.RawMessage(nil), raw...)
}

type responseSetter interface{ setResponse(ResponseMeta, []byte) }

// Quote is returned by every Quote method (dry_run): what would be authorized. Nothing is charged.
type Quote struct {
	apiResponse
	Object string `json:"object"`
	// CostEstimate is a conservative estimate sized from the request, not a cap. The final charge
	// follows the actual usage (ChargeBasis "actual_usage"), is usually lower, and can be higher when
	// the model used more than estimated, whether or not the call sets max_cost_estimate (MaxCostEstimate):
	// that limit checks the estimate only.
	CostEstimate Money  `json:"cost_estimate"`
	Currency     string `json:"currency"`
	ChargeBasis  string `json:"charge_basis"`
	// MaxCostEstimate is the request's max_cost_estimate; nil when none was set.
	MaxCostEstimate *Money `json:"max_cost_estimate"`
}

// TaskStatus values; succeeded, failed and canceled are terminal.
type TaskStatus string

const (
	TaskQueued     TaskStatus = "queued"
	TaskProcessing TaskStatus = "processing"
	TaskSucceeded  TaskStatus = "succeeded"
	TaskFailed     TaskStatus = "failed"
	TaskCanceled   TaskStatus = "canceled"
)

// Terminal reports whether the status is final.
func (s TaskStatus) Terminal() bool {
	return s == TaskSucceeded || s == TaskFailed || s == TaskCanceled
}

// Cancellable reports whether a task in this status can be canceled: only a queued task (it has not
// started). The status can change between a read and a cancel; the cancel's answer is the authority.
func (s TaskStatus) Cancellable() bool { return s == TaskQueued }

// TaskError is stored on a failed task (same vocabulary as APIError, no request id).
type TaskError struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Param   string `json:"param,omitempty"`
}

// Task is a unified asynchronous task. Cost is set once the task is terminal; CostEstimate, the
// conservative estimate it was quoted (not a cap), stays beside it so the two can be compared, and
// MaxCostEstimate is the limit on the estimate it was created under (nil when none was set): Cost follows
// the actual usage and can be above it. While
// queued (waiting for a free concurrency slot), QueuePosition is its place in its pool's queue (1 =
// next to start); nil in every other status.
type Task struct {
	apiResponse
	ID            string         `json:"id"`
	Object        string         `json:"object"`
	Model         string         `json:"model"`
	Status        TaskStatus     `json:"status"`
	QueuePosition *int           `json:"queue_position"`
	Progress      int            `json:"progress"`
	Output        map[string]any `json:"output"`
	// OutputExpired: the result files are gone (retention ended at ExpiresAt, or they were
	// deleted); Output then carries no URLs.
	OutputExpired   bool           `json:"output_expired"`
	Error           *TaskError     `json:"error"`
	Cost            *Money         `json:"cost"`
	CostEstimate    *Money         `json:"cost_estimate"`
	MaxCostEstimate *Money         `json:"max_cost_estimate"`
	Currency        string         `json:"currency"`
	Usage           map[string]any `json:"usage"`
	CreatedAt       int64          `json:"created_at"`
	// QueuedAt: when it began waiting in the queue; nil when it started as soon as it was created.
	QueuedAt *int64 `json:"queued_at"`
	// StartedAt: when it left the queue and started; nil while queued and if it never started.
	StartedAt   *int64            `json:"started_at"`
	CompletedAt *int64            `json:"completed_at"`
	ExpiresAt   int64             `json:"expires_at"`
	Metadata    map[string]string `json:"metadata"`
}

// TaskList is one page of tasks.
type TaskList struct {
	apiResponse
	Object     string  `json:"object"`
	Data       []*Task `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

// ---- chat ----

// ChatMessage is one message of a chat request. Content is a string or a slice of content parts.
type ChatMessage struct {
	Role       string         `json:"role"`
	Content    any            `json:"content"`
	Name       string         `json:"name,omitempty"`
	ToolCalls  []ChatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

// ChatToolCall is a function call requested by the model.
type ChatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// ChatUsage carries the token counts and the final charge.
type ChatUsage struct {
	PromptTokens        int    `json:"prompt_tokens"`
	CompletionTokens    int    `json:"completion_tokens"`
	TotalTokens         int    `json:"total_tokens"`
	Cost                Money  `json:"cost"`
	Currency            string `json:"currency"`
	PromptTokensDetails *struct {
		CachedTokens     int `json:"cached_tokens,omitempty"`
		CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
		AudioTokens      int `json:"audio_tokens,omitempty"`
		// CachedAudioTokens are in neither CachedTokens nor AudioTokens.
		CachedAudioTokens int `json:"cached_audio_tokens,omitempty"`
	} `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens,omitempty"`
		AudioTokens     int `json:"audio_tokens,omitempty"`
	} `json:"completion_tokens_details,omitempty"`
}

// ChatCompletionMessage is the assistant message of a choice.
type ChatCompletionMessage struct {
	Role             string         `json:"role"`
	Content          *string        `json:"content"`
	ReasoningContent *string        `json:"reasoning_content,omitempty"`
	Refusal          *string        `json:"refusal,omitempty"`
	ToolCalls        []ChatToolCall `json:"tool_calls,omitempty"`
}

// Text returns the content, or "" when the message only carries tool calls.
func (m ChatCompletionMessage) Text() string {
	if m.Content == nil {
		return ""
	}
	return *m.Content
}

// ChatCompletionChoice is one choice of a completion.
type ChatCompletionChoice struct {
	Index        int                   `json:"index"`
	Message      ChatCompletionMessage `json:"message"`
	FinishReason string                `json:"finish_reason"`
}

// ChatCompletion is a synchronous chat completion.
type ChatCompletion struct {
	apiResponse
	ID                string                 `json:"id"`
	Object            string                 `json:"object"`
	Created           int64                  `json:"created"`
	Model             string                 `json:"model"`
	Choices           []ChatCompletionChoice `json:"choices"`
	Usage             ChatUsage              `json:"usage"`
	SystemFingerprint string                 `json:"system_fingerprint,omitempty"`
}

// ChatCompletionChunk is one SSE payload of a streamed completion.
type ChatCompletionChunk struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role             string  `json:"role,omitempty"`
			Content          *string `json:"content,omitempty"`
			ReasoningContent *string `json:"reasoning_content,omitempty"`
			Refusal          *string `json:"refusal,omitempty"`
			ToolCalls        []struct {
				Index    int    `json:"index"`
				ID       string `json:"id,omitempty"`
				Type     string `json:"type,omitempty"`
				Function *struct {
					Name      string `json:"name,omitempty"`
					Arguments string `json:"arguments,omitempty"`
				} `json:"function,omitempty"`
			} `json:"tool_calls,omitempty"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	// Usage is set on the final chunk only.
	Usage *ChatUsage `json:"usage"`
}

// ---- embeddings, images, audio ----

// EmbeddingsResponse holds the vectors and the charge.
type EmbeddingsResponse struct {
	apiResponse
	Object string `json:"object"`
	Data   []struct {
		Object string `json:"object"`
		Index  int    `json:"index"`
		// Embedding is []float64 (encoding_format float) or a base64 string.
		Embedding json.RawMessage `json:"embedding"`
	} `json:"data"`
	Model string `json:"model"`
	Usage struct {
		PromptTokens int    `json:"prompt_tokens"`
		TotalTokens  int    `json:"total_tokens"`
		Cost         Money  `json:"cost"`
		Currency     string `json:"currency"`
	} `json:"usage"`
}

// Vector decodes data[i].embedding of a float response.
func (r *EmbeddingsResponse) Vector(i int) ([]float64, error) {
	var v []float64
	err := json.Unmarshal(r.Data[i].Embedding, &v)
	return v, err
}

// ImagesResponse is the OpenAI image shape plus the charge.
type ImagesResponse struct {
	apiResponse
	Created int64 `json:"created"`
	Data    []struct {
		URL           string `json:"url,omitempty"`
		B64JSON       string `json:"b64_json,omitempty"`
		RevisedPrompt string `json:"revised_prompt,omitempty"`
		// Role says what the image is when a request returns more than its result ("base" and
		// "layer" for an image split into layers); empty for the result itself. Index is its
		// place in the stack (0 at the bottom), Box where it sits on the base image in pixels
		// (left, top, right, bottom), Name and Description the model's words about it.
		Role        string `json:"role,omitempty"`
		Index       *int   `json:"index,omitempty"`
		Name        string `json:"name,omitempty"`
		Description string `json:"description,omitempty"`
		Box         []int  `json:"box,omitempty"`
		Width       int    `json:"width,omitempty"`
		Height      int    `json:"height,omitempty"`
	} `json:"data"`
	Usage    map[string]any `json:"usage,omitempty"`
	Cost     Money          `json:"cost"`
	Currency string         `json:"currency"`
}

// TranscriptionResponse is the JSON transcription.
type TranscriptionResponse struct {
	apiResponse
	Text     string  `json:"text"`
	Language string  `json:"language,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Segments []struct {
		ID    int     `json:"id"`
		Start float64 `json:"start"`
		End   float64 `json:"end"`
		Text  string  `json:"text"`
	} `json:"segments,omitempty"`
	Usage    map[string]any `json:"usage"`
	Cost     Money          `json:"cost"`
	Currency string         `json:"currency"`
}

// ---- models ----

// PriceItem is one price line; Price is an exact decimal string (4 to 9 places).
type PriceItem struct {
	Meter      string         `json:"meter"`
	Per        int64          `json:"per"`
	Price      string         `json:"price"`
	Conditions map[string]any `json:"conditions,omitempty"`
	Label      string         `json:"label,omitempty"`
	// Reference restates the price in a unit people know, for display only (a token-billed video
	// model: the price of one second). The charge is always the meter quantity × Price. Nil on
	// most lines.
	Reference *PriceReference `json:"reference,omitempty"`
	// Increment is the started unit the line is charged in: the quantity is rounded up to a multiple
	// of it before Price applies ("1": every started second). "" when the exact quantity is charged.
	Increment string `json:"increment,omitempty"`
	// Included is how many units of the line every request gets without charge (1: the first input
	// image is free). 0 when every unit is charged.
	Included int64 `json:"included,omitempty"`
}

// PriceReference is a price restated per one unit of another meter; Price is an exact decimal
// string and approximate.
type PriceReference struct {
	Meter string `json:"meter"`
	Price string `json:"price"`
}

// ModelPricing lists a model's prices (the calling account's prices when authenticated).
type ModelPricing struct {
	Currency      string      `json:"currency"`
	Type          string      `json:"type"`
	StartingPrice *PriceItem  `json:"starting_price"`
	Items         []PriceItem `json:"items"`
	MinCharge     *Money      `json:"min_charge,omitempty"`
}

// Model is a catalogue entry.
type Model struct {
	apiResponse
	ID          string   `json:"id"`
	Object      string   `json:"object"`
	DisplayName string   `json:"display_name"`
	Vendor      string   `json:"vendor,omitempty"`
	Modality    string   `json:"modality"`
	TaskTypes   []string `json:"task_types"`
	Mode        string   `json:"mode"`
	Endpoint    string   `json:"endpoint"`
	Status      string   `json:"status"`
	// RetiresAt is the Unix time (seconds) a deprecated model stops working: from then on it leaves
	// the list and calls to it fail with model_retired (for 90 days, then model_not_found). Zero
	// when no end time is set.
	RetiresAt int64 `json:"retires_at,omitempty"`
	// Replacement is the ID of the model to move to; empty when none is named.
	Replacement string       `json:"replacement,omitempty"`
	Tags        []string     `json:"tags"`
	Description string       `json:"description"`
	Pricing     ModelPricing `json:"pricing"`
	CreatedAt   int64        `json:"created_at"`
}

// ModelExample is a ready-to-send input of a model.
type ModelExample struct {
	Title         string         `json:"title"`
	Input         map[string]any `json:"input"`
	OutputPreview map[string]any `json:"output_preview,omitempty"`
}

// ModelDetail is a model with its JSON Schemas and examples.
type ModelDetail struct {
	Model
	// ChatInputs are the kinds of file a chat model reads in its messages beside text: image, audio,
	// video, document. Empty: text only, or not a chat model.
	ChatInputs   []string       `json:"chat_inputs,omitempty"`
	InputSchema  map[string]any `json:"input_schema"`
	OutputSchema map[string]any `json:"output_schema"`
	Examples     []ModelExample `json:"examples"`
}

// ModelList is the catalogue.
type ModelList struct {
	apiResponse
	Object string   `json:"object"`
	Data   []*Model `json:"data"`
}

// ---- account ----

// ConcurrencyNextTier is the next tier of a pool's concurrency limit.
type ConcurrencyNextTier struct {
	MinSpend    Money `json:"min_spend"`
	Concurrency int   `json:"concurrency"`
	// Remaining is the additional 28-day spend needed to reach it.
	Remaining Money `json:"remaining"`
}

// ConcurrencyPool is one concurrency pool of the account: a category's shared pool (Model "") or
// a model's own pool. Limit nil means unlimited, 0 that the pool's models are not available.
type ConcurrencyPool struct {
	// Model is set on a model's own pool ("" on a category pool).
	Model    string `json:"model,omitempty"`
	Category string `json:"category"`
	Limit    *int   `json:"limit"`
	// InUse: synchronous requests in progress plus started, unfinished tasks.
	InUse int `json:"in_use"`
	// Queued: tasks waiting for a free slot.
	Queued int `json:"queued"`
	// NextTier is nil when the limit does not depend on spend or is at its top tier.
	NextTier *ConcurrencyNextTier `json:"next_tier"`
	// DowngradeTo is the limit once the pending downgrade (DowngradeAt) takes effect.
	DowngradeTo *int `json:"downgrade_to"`
}

// AccountConcurrency lists every pool. A request to a model counts in the model's own pool when it
// is listed in Models, otherwise in its category's pool.
type AccountConcurrency struct {
	Spend28d   Money `json:"spend_28d"`
	WindowDays int   `json:"window_days"`
	// DowngradeAt: when a pending tier downgrade takes effect (Unix seconds); nil when none.
	DowngradeAt *int64             `json:"downgrade_at"`
	Categories  []*ConcurrencyPool `json:"categories"`
	Models      []*ConcurrencyPool `json:"models"`
}

// Account is the balance, the concurrency pools and the limits of the calling key.
type Account struct {
	apiResponse
	Object      string             `json:"object"`
	ID          string             `json:"id"`
	Status      string             `json:"status"`
	Balance     Money              `json:"balance"`
	Available   Money              `json:"available"`
	Currency    string             `json:"currency"`
	Concurrency AccountConcurrency `json:"concurrency"`
	Limits      struct {
		MonthlySpendLimit *Money `json:"monthly_spend_limit"`
		MonthSpend        Money  `json:"month_spend"`
	} `json:"limits"`
	Key struct {
		ID               string   `json:"id"`
		Name             string   `json:"name"`
		Kind             string   `json:"kind"`
		Scopes           []string `json:"scopes"`
		DailyLimit       *Money   `json:"daily_limit"`
		MonthlyLimit     *Money   `json:"monthly_limit"`
		DaySpend         Money    `json:"day_spend"`
		MonthSpend       Money    `json:"month_spend"`
		ConcurrencyLimit *int     `json:"concurrency_limit"`
	} `json:"key"`
}

// ---- files ----

// FileUpload holds the direct-upload instructions of a new file.
type FileUpload struct {
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt int64             `json:"expires_at"`
}

// FileMedia is what was measured from the content when the file became ready; a member that does
// not apply to the media type is zero.
type FileMedia struct {
	Width           int     `json:"width,omitempty"`
	Height          int     `json:"height,omitempty"`
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
	FPS             float64 `json:"fps,omitempty"`
}

// File is an input file or a file of the asset library; once Status is "ready", URL (or the ID) is
// accepted by any URL input parameter.
type File struct {
	apiResponse
	ID          string  `json:"id"`
	Object      string  `json:"object"`
	Filename    string  `json:"filename"`
	ContentType string  `json:"content_type"`
	Size        int64   `json:"size"`
	Status      string  `json:"status"`
	URL         *string `json:"url"`
	CreatedAt   int64   `json:"created_at"`
	// ExpiresAt is the Unix time (seconds) the file is deleted; nil for a library file, which is
	// kept until it is deleted.
	ExpiresAt *int64 `json:"expires_at"`
	// Purpose is "input" (a one-off input that expires) or "library".
	Purpose string `json:"purpose,omitempty"`
	// Folder, Tags and SHA256 are set for library files only; Folder "" is the top level.
	Folder string   `json:"folder,omitempty"`
	Tags   []string `json:"tags,omitempty"`
	SHA256 string   `json:"sha256,omitempty"`
	// Media is nil until the file is ready.
	Media *FileMedia `json:"media,omitempty"`
	// Upload is present only in the answer of Files.New, and nil there when the library already
	// holds the same bytes: there is nothing to send.
	Upload *FileUpload `json:"upload,omitempty"`
}

// FileList is one page of the asset library.
type FileList struct {
	apiResponse
	Object     string  `json:"object"`
	Data       []*File `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

// FileDeleted confirms a deletion.
type FileDeleted struct {
	apiResponse
	ID      string `json:"id"`
	Object  string `json:"object"`
	Deleted bool   `json:"deleted"`
}

// FileUsageFolder is one folder of the asset library with what it holds directly.
type FileUsageFolder struct {
	// Path of the folder; "" is the top level.
	Path  string `json:"path"`
	Files int64  `json:"files"`
	Bytes int64  `json:"bytes"`
}

// FileUsage is what the asset library holds (BytesUsed, pending uploads included) against what it
// may hold (BytesLimit), with every folder that holds a file, and whether the account has opened
// its library: files can be added only to an open one (FilesService.Enable).
type FileUsage struct {
	apiResponse
	Object     string `json:"object"`
	BytesUsed  int64  `json:"bytes_used"`
	BytesLimit int64  `json:"bytes_limit"`
	Files      int64  `json:"files"`
	// Enabled reports whether the account has opened its asset library.
	Enabled bool `json:"enabled"`
	// EnabledAt is when the library was opened (Unix seconds); nil while it is not open.
	EnabledAt *int64 `json:"enabled_at"`
	// MinPaid is the total the account must have paid before it can open its library; "0.0000"
	// means there is no condition.
	MinPaid Money `json:"min_paid"`
	// Paid is what the account has paid so far.
	Paid Money `json:"paid"`
	// Eligible reports whether the account may open its library now: it is open already, or Paid
	// has reached MinPaid.
	Eligible bool              `json:"eligible"`
	Folders  []FileUsageFolder `json:"folders"`
}

// ---- videos (OpenAI Videos-compatible) ----

// Video is a task of a video model in the OpenAI Videos shape.
type Video struct {
	apiResponse
	ID           string     `json:"id"`
	Object       string     `json:"object"`
	Model        string     `json:"model"`
	Status       string     `json:"status"`
	Progress     int        `json:"progress"`
	CreatedAt    int64      `json:"created_at"`
	CompletedAt  *int64     `json:"completed_at"`
	ExpiresAt    int64      `json:"expires_at"`
	Prompt       *string    `json:"prompt"`
	Seconds      *string    `json:"seconds"`
	Size         *string    `json:"size"`
	Error        *TaskError `json:"error"`
	Cost         *Money     `json:"cost"`
	CostEstimate *Money     `json:"cost_estimate"`
	Currency     string     `json:"currency"`
}

// VideoList is one page of videos.
type VideoList struct {
	apiResponse
	Object  string   `json:"object"`
	Data    []*Video `json:"data"`
	FirstID *string  `json:"first_id"`
	LastID  *string  `json:"last_id"`
	HasMore bool     `json:"has_more"`
}

// VideoDeleted confirms a deletion.
type VideoDeleted struct {
	apiResponse
	ID      string `json:"id"`
	Object  string `json:"object"`
	Deleted bool   `json:"deleted"`
}

// ---- compatibility surfaces ----

// Message is an Anthropic Messages-compatible response.
type Message struct {
	apiResponse
	ID           string           `json:"id"`
	Type         string           `json:"type"`
	Role         string           `json:"role"`
	Model        string           `json:"model"`
	Content      []map[string]any `json:"content"`
	StopReason   *string          `json:"stop_reason"`
	StopSequence *string          `json:"stop_sequence"`
	Usage        struct {
		InputTokens              int    `json:"input_tokens"`
		OutputTokens             int    `json:"output_tokens"`
		CacheCreationInputTokens int    `json:"cache_creation_input_tokens,omitempty"`
		CacheReadInputTokens     int    `json:"cache_read_input_tokens,omitempty"`
		Cost                     Money  `json:"cost,omitempty"`
		Currency                 string `json:"currency,omitempty"`
	} `json:"usage"`
}

// Text joins the text blocks.
func (m *Message) Text() string {
	s := ""
	for _, b := range m.Content {
		if b["type"] == "text" {
			if t, ok := b["text"].(string); ok {
				s += t
			}
		}
	}
	return s
}

// Response is an OpenAI Responses-compatible response.
type Response struct {
	apiResponse
	ID        string           `json:"id"`
	Object    string           `json:"object"`
	CreatedAt int64            `json:"created_at"`
	Status    string           `json:"status"`
	Model     string           `json:"model"`
	Output    []map[string]any `json:"output"`
	Error     map[string]any   `json:"error"`
	Usage     *struct {
		InputTokens  int    `json:"input_tokens"`
		OutputTokens int    `json:"output_tokens"`
		TotalTokens  int    `json:"total_tokens"`
		Cost         Money  `json:"cost,omitempty"`
		Currency     string `json:"currency,omitempty"`
	} `json:"usage"`
}

// OutputText joins the output_text parts of the message items.
func (r *Response) OutputText() string {
	s := ""
	for _, item := range r.Output {
		if item["type"] != "message" {
			continue
		}
		parts, _ := item["content"].([]any)
		for _, p := range parts {
			if m, ok := p.(map[string]any); ok && m["type"] == "output_text" {
				if t, ok := m["text"].(string); ok {
					s += t
				}
			}
		}
	}
	return s
}

// StreamEvent is one event of a Messages or Responses stream.
type StreamEvent struct {
	Type string `json:"type"`
	// Raw is the whole event; decode it into the shape of Type.
	Raw json.RawMessage `json:"-"`
}

// UnmarshalJSON keeps the raw event next to its type.
func (e *StreamEvent) UnmarshalJSON(b []byte) error {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return err
	}
	e.Type = head.Type
	e.Raw = append(json.RawMessage(nil), b...)
	return nil
}

// ---- webhooks ----

// WebhookEvent is a verified webhook delivery. Data is the full payload of the event type.
type WebhookEvent struct {
	ID        string          `json:"id"`
	Object    string          `json:"object"`
	Type      string          `json:"type"`
	CreatedAt int64           `json:"created_at"`
	Data      json.RawMessage `json:"data"`
}

// Task decodes the task snapshot of a task.* event.
func (e *WebhookEvent) Task() (*Task, error) {
	var t Task
	if err := json.Unmarshal(e.Data, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// BalanceLow is the payload of a balance.low event.
type BalanceLow struct {
	Available Money  `json:"available"`
	Balance   Money  `json:"balance"`
	Threshold Money  `json:"threshold"`
	Currency  string `json:"currency"`
}

// BalanceLow decodes the payload of a balance.low event.
func (e *WebhookEvent) BalanceLow() (*BalanceLow, error) {
	var b BalanceLow
	if err := json.Unmarshal(e.Data, &b); err != nil {
		return nil, err
	}
	return &b, nil
}
