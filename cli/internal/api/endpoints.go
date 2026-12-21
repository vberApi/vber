package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// ListModelsParams filter the catalogue.
type ListModelsParams struct {
	Modality string
	TaskType string
	Locale   string
}

// ListModels is GET /v1/models.
func (c *Client) ListModels(ctx context.Context, p ListModelsParams) (*ModelList, *Response, error) {
	q := url.Values{}
	setIf(q, "modality", p.Modality)
	setIf(q, "task_type", p.TaskType)
	setIf(q, "locale", p.Locale)
	var out ModelList
	res, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/v1/models", Query: q}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// GetModel is GET /v1/models/{id}.
func (c *Client) GetModel(ctx context.Context, id, locale string) (*ModelDetail, *Response, error) {
	q := url.Values{}
	setIf(q, "locale", locale)
	var out ModelDetail
	res, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/v1/models/" + url.PathEscape(id), Query: q}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// GetAccount is GET /v1/account.
func (c *Client) GetAccount(ctx context.Context) (*Account, *Response, error) {
	var out Account
	res, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/v1/account"}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// ListTasksParams filter the task list.
type ListTasksParams struct {
	Status        string
	Model         string
	Limit         int
	Cursor        string
	CreatedAfter  int64
	CreatedBefore int64
}

// ListTasks is GET /v1/tasks.
func (c *Client) ListTasks(ctx context.Context, p ListTasksParams) (*TaskList, *Response, error) {
	q := url.Values{}
	setIf(q, "status", p.Status)
	setIf(q, "model", p.Model)
	setIf(q, "cursor", p.Cursor)
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.CreatedAfter > 0 {
		q.Set("created_after", strconv.FormatInt(p.CreatedAfter, 10))
	}
	if p.CreatedBefore > 0 {
		q.Set("created_before", strconv.FormatInt(p.CreatedBefore, 10))
	}
	var out TaskList
	res, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/v1/tasks", Query: q}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// GetTask is GET /v1/tasks/{id}.
func (c *Client) GetTask(ctx context.Context, id string) (*Task, *Response, error) {
	var out Task
	res, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/v1/tasks/" + url.PathEscape(id)}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// CancelTask is POST /v1/tasks/{id}/cancel (idempotent by nature).
func (c *Client) CancelTask(ctx context.Context, id string) (*Task, *Response, error) {
	var out Task
	res, err := c.Do(ctx, Request{Method: http.MethodPost, Path: "/v1/tasks/" + url.PathEscape(id) + "/cancel", Idempotent: true}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// TaskCreate is the POST /v1/tasks body.
type TaskCreate struct {
	Model      string            `json:"model"`
	Input      map[string]any    `json:"input"`
	WebhookURL string            `json:"webhook_url,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	MaxCost    string            `json:"max_cost,omitempty"`
	DryRun     bool              `json:"dry_run,omitempty"`
}

// Generate POSTs a JSON body to a generation endpoint with an Idempotency-Key, so retries never
// double-charge. The raw body is returned for the caller to decode (it may be a Quote).
func (c *Client) Generate(ctx context.Context, path string, body any, idempotencyKey string) (*Response, error) {
	h := http.Header{}
	if idempotencyKey == "" {
		idempotencyKey = NewIdempotencyKey()
	}
	h.Set("Idempotency-Key", idempotencyKey)
	return c.Do(ctx, Request{Method: http.MethodPost, Path: path, Body: body, Header: h, Idempotent: true}, nil)
}

// CreateFile is POST /v1/files.
func (c *Client) CreateFile(ctx context.Context, f FileCreate) (*File, error) {
	var out File
	if _, err := c.Do(ctx, Request{Method: http.MethodPost, Path: "/v1/files", Body: f}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetFile is GET /v1/files/{id}.
func (c *Client) GetFile(ctx context.Context, id string) (*File, error) {
	var out File
	if _, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/v1/files/" + url.PathEscape(id)}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func setIf(q url.Values, k, v string) {
	if v != "" {
		q.Set(k, v)
	}
}
