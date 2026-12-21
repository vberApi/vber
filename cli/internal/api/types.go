package api

import "encoding/json"

// Types mirror the public contract (api/openapi.yaml). Only public/owner-level fields exist there,
// and only the fields the CLI renders are declared here; --json output always prints the raw body.

// PriceItem is one public price line.
type PriceItem struct {
	Meter      string         `json:"meter"`
	Per        int64          `json:"per"`
	Price      string         `json:"price"`
	Conditions map[string]any `json:"conditions,omitempty"`
	Label      string         `json:"label,omitempty"`
}

// Pricing is ModelPricing.
type Pricing struct {
	Currency      string      `json:"currency"`
	Type          string      `json:"type"`
	StartingPrice *PriceItem  `json:"starting_price"`
	Items         []PriceItem `json:"items"`
	MinCharge     string      `json:"min_charge,omitempty"`
}

// Model is a catalogue entry.
type Model struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"display_name"`
	Vendor      string   `json:"vendor,omitempty"`
	Modality    string   `json:"modality"`
	TaskTypes   []string `json:"task_types"`
	Mode        string   `json:"mode"`
	Endpoint    string   `json:"endpoint"`
	Status      string   `json:"status"`
	Tags        []string `json:"tags"`
	Description string   `json:"description"`
	Pricing     Pricing  `json:"pricing"`
	CreatedAt   int64    `json:"created_at"`
}

// ModelExample is one documented input.
type ModelExample struct {
	Title string         `json:"title"`
	Input map[string]any `json:"input"`
}

// ModelDetail adds the schemas.
type ModelDetail struct {
	Model
	InputSchema  map[string]any `json:"input_schema"`
	OutputSchema map[string]any `json:"output_schema"`
	Examples     []ModelExample `json:"examples"`
}

// ModelList is GET /v1/models.
type ModelList struct {
	Data []Model `json:"data"`
}

// Quote is the dry_run answer.
type Quote struct {
	Object       string  `json:"object"`
	CostEstimate string  `json:"cost_estimate"` // conservative estimate, not a cap (only max_cost bounds the charge)
	Currency     string  `json:"currency"`
	ChargeBasis  string  `json:"charge_basis"` // "actual_usage": the charge follows what the model consumed
	MaxCost      *string `json:"max_cost"`     // the request's max_cost; nil when none was set
}

// Task is the unified task object.
type Task struct {
	ID     string `json:"id"`
	Model  string `json:"model"`
	Status string `json:"status"`
	// QueuePosition is the task's place in its concurrency pool's queue while queued (1 = next to
	// start); nil in every other status.
	QueuePosition *int               `json:"queue_position"`
	Progress      int                `json:"progress"`
	Output        map[string]any     `json:"output"`
	OutputExpired bool               `json:"output_expired"` // the result files are gone: Output has no URLs
	Error         *TaskError         `json:"error"`
	Cost          *string            `json:"cost"`
	CostEstimate  *string            `json:"cost_estimate"` // the quote; kept once terminal (not a cap)
	MaxCost       *string            `json:"max_cost"`      // the charge limit it runs under; nil = none
	Currency      string             `json:"currency"`
	Usage         map[string]float64 `json:"usage"`
	CreatedAt     int64              `json:"created_at"`
	QueuedAt      *int64             `json:"queued_at"` // when it began waiting; nil when it started at once
	StartedAt     *int64             `json:"started_at"`
	CompletedAt   *int64             `json:"completed_at"`
	ExpiresAt     int64              `json:"expires_at"`
	Metadata      map[string]string  `json:"metadata"`
}

// Terminal reports whether the task can no longer change.
func (t *Task) Terminal() bool {
	return t.Status == "succeeded" || t.Status == "failed" || t.Status == "canceled"
}

// Cancellable reports whether the task can still be canceled: only while it is queued (it has not
// started). The API's answer to a cancel is the authority; this only steers hints and completion.
func (t *Task) Cancellable() bool { return t.Status == "queued" }

// TaskList is GET /v1/tasks.
type TaskList struct {
	Data       []Task  `json:"data"`
	NextCursor *string `json:"next_cursor"`
}

// Upload is the direct-upload instruction of a new file.
type Upload struct {
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers"`
	ExpiresAt int64             `json:"expires_at"`
}

// File is an input upload.
type File struct {
	ID          string  `json:"id"`
	Filename    string  `json:"filename"`
	ContentType string  `json:"content_type"`
	Size        int64   `json:"size"`
	Status      string  `json:"status"`
	URL         *string `json:"url"`
	ExpiresAt   int64   `json:"expires_at"`
	Upload      *Upload `json:"upload,omitempty"`
}

// FileCreate is the POST /v1/files body.
type FileCreate struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256,omitempty"`
}

// NextTier is the next tier of a pool's concurrency limit.
type NextTier struct {
	MinSpend    string `json:"min_spend"`
	Concurrency int    `json:"concurrency"`
	Remaining   string `json:"remaining"`
}

// Pool is one concurrency pool of the account: a category's shared pool (Model "") or a model's own
// pool. Limit nil means unlimited, 0 that the pool's models are not available.
type Pool struct {
	Model       string    `json:"model,omitempty"`
	Category    string    `json:"category"`
	Limit       *int      `json:"limit"`
	InUse       int       `json:"in_use"`
	Queued      int       `json:"queued"`
	NextTier    *NextTier `json:"next_tier"`
	DowngradeTo *int      `json:"downgrade_to"`
}

// Account is GET /v1/account.
type Account struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Balance     string `json:"balance"`
	Available   string `json:"available"`
	Currency    string `json:"currency"`
	Concurrency struct {
		Spend28d    string `json:"spend_28d"`
		WindowDays  int    `json:"window_days"`
		DowngradeAt *int64 `json:"downgrade_at"`
		Categories  []Pool `json:"categories"`
		Models      []Pool `json:"models"`
	} `json:"concurrency"`
	Limits struct {
		MonthlySpendLimit *string `json:"monthly_spend_limit"`
		MonthSpend        string  `json:"month_spend"`
	} `json:"limits"`
	Key struct {
		ID               string   `json:"id"`
		Name             string   `json:"name"`
		Kind             string   `json:"kind"`
		Scopes           []string `json:"scopes"`
		DailyLimit       *string  `json:"daily_limit"`
		MonthlyLimit     *string  `json:"monthly_limit"`
		DaySpend         string   `json:"day_spend"`
		MonthSpend       string   `json:"month_spend"`
		ConcurrencyLimit *int     `json:"concurrency_limit"`
	} `json:"key"`
}

// ChatUsage is the usage of a chat completion.
type ChatUsage struct {
	PromptTokens            int    `json:"prompt_tokens"`
	CompletionTokens        int    `json:"completion_tokens"`
	TotalTokens             int    `json:"total_tokens"`
	Cost                    string `json:"cost"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details,omitempty"`
}

// ChatMessage is one message of a conversation.
type ChatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// ChatCompletion is the non-streaming answer.
type ChatCompletion struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"`
			Refusal          *string `json:"refusal"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *ChatUsage `json:"usage"`
}

// ChatChunk is one SSE payload of a streamed completion (or an error event).
type ChatChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content          *string `json:"content"`
			ReasoningContent *string `json:"reasoning_content"`
			Refusal          *string `json:"refusal"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *ChatUsage `json:"usage"`
	Error *Error     `json:"error"`
}

// ImagesResponse is the synchronous image answer.
type ImagesResponse struct {
	Created int64 `json:"created"`
	Data    []struct {
		URL           string `json:"url,omitempty"`
		B64JSON       string `json:"b64_json,omitempty"`
		RevisedPrompt string `json:"revised_prompt,omitempty"`
	} `json:"data"`
	Cost     string `json:"cost"`
	Currency string `json:"currency"`
}

// Transcription is the JSON transcription answer.
type Transcription struct {
	Text     string  `json:"text"`
	Language string  `json:"language,omitempty"`
	Duration float64 `json:"duration,omitempty"`
	Cost     string  `json:"cost"`
}

// IsQuote reports whether a generation answer is a dry-run quote.
func IsQuote(raw json.RawMessage) bool {
	var probe struct {
		Object string `json:"object"`
	}
	return json.Unmarshal(raw, &probe) == nil && probe.Object == "quote"
}
