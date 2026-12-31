package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	Model           string            `json:"model"`
	Input           map[string]any    `json:"input"`
	WebhookURL      string            `json:"webhook_url,omitempty"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	MaxCostEstimate string            `json:"max_cost_estimate,omitempty"`
	DryRun          bool              `json:"dry_run,omitempty"`
}

// Generate POSTs a JSON body to a generation endpoint with an Idempotency-Key, so retries never
// double-charge. The raw body is returned for the caller to decode (it may be a Quote).
func (c *Client) Generate(ctx context.Context, path string, body any, idempotencyKey string) (*Response, error) {
	h := http.Header{}
	if idempotencyKey == "" {
		idempotencyKey = NewIdempotencyKey()
	}
	h.Set("Idempotency-Key", idempotencyKey)
	r := Request{Method: http.MethodPost, Path: path, Body: body, Header: h, Idempotent: true, DryRun: isDryRun(body)}
	res, err := c.Do(ctx, r, nil)
	if err != nil {
		return res, err
	}
	// A success that is not JSON (a proxy's page, say) is not the result, but the request may have
	// run: its key gets the result.
	var doc json.RawMessage
	if err := json.Unmarshal(res.Body, &doc); err != nil {
		return res, unanswered(r, true, c.base.Host, fmt.Errorf("unexpected answer: %w", err))
	}
	return res, nil
}

func isDryRun(body any) bool {
	switch b := body.(type) {
	case TaskCreate:
		return b.DryRun
	case map[string]any:
		return b["dry_run"] == true
	}
	return false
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

// ListFilesParams filter the asset library. Folder nil lists every folder; "" is the top level.
type ListFilesParams struct {
	Folder    *string
	Recursive bool
	Type      string
	Tag       string
	Query     string
	Limit     int
	Cursor    string
}

// ListFiles is GET /v1/files: the asset library, newest first.
func (c *Client) ListFiles(ctx context.Context, p ListFilesParams) (*FileList, *Response, error) {
	q := url.Values{}
	if p.Folder != nil {
		q.Set("folder", *p.Folder)
	}
	if p.Recursive {
		q.Set("recursive", "true")
	}
	setIf(q, "type", p.Type)
	setIf(q, "tag", p.Tag)
	setIf(q, "q", p.Query)
	setIf(q, "cursor", p.Cursor)
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	var out FileList
	res, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/v1/files", Query: q}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// UpdateFile is PATCH /v1/files/{id}: rename, move or re-tag a library file. A PATCH sets the
// members to the given values, so it is safe to repeat.
func (c *Client) UpdateFile(ctx context.Context, id string, u FileUpdate) (*File, *Response, error) {
	var out File
	res, err := c.Do(ctx, Request{Method: http.MethodPatch, Path: "/v1/files/" + url.PathEscape(id), Body: u, Idempotent: true}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// DeleteFile is DELETE /v1/files/{id}.
func (c *Client) DeleteFile(ctx context.Context, id string) (*FileDeleted, *Response, error) {
	var out FileDeleted
	res, err := c.Do(ctx, Request{Method: http.MethodDelete, Path: "/v1/files/" + url.PathEscape(id)}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// GetFileUsage is GET /v1/files/usage.
func (c *Client) GetFileUsage(ctx context.Context) (*FileUsage, *Response, error) {
	var out FileUsage
	res, err := c.Do(ctx, Request{Method: http.MethodGet, Path: "/v1/files/usage"}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// EnableFileLibrary is POST /v1/files/enable: the account opens its asset library. Opening an open
// library changes nothing; an account that has not paid enough in total is refused with 400
// invalid_parameter.
func (c *Client) EnableFileLibrary(ctx context.Context) (*FileUsage, *Response, error) {
	var out FileUsage
	res, err := c.Do(ctx, Request{Method: http.MethodPost, Path: "/v1/files/enable"}, &out)
	if err != nil {
		return nil, res, err
	}
	return &out, res, nil
}

// FileContentURL is GET /v1/files/{id}/content: the short-lived link the API redirects to. The
// redirect is not followed here: the link is fetched by the transfer client, which never carries
// the API key (Download).
func (c *Client) FileContentURL(ctx context.Context, id string) (string, error) {
	hc := *c.http
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	nc := *c
	nc.http = &hc
	r := Request{Method: http.MethodGet, Path: "/v1/files/" + url.PathEscape(id) + "/content"}
	resp, _, err := nc.send(ctx, r, false)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return "", decodeError(resp, body)
	}
	loc := resp.Header.Get("Location")
	if resp.StatusCode < 300 || loc == "" {
		return "", fmt.Errorf("unexpected response from %s: HTTP %d without a redirect", r.Path, resp.StatusCode)
	}
	u, err := c.base.Parse(loc)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("the API returned an invalid download link")
	}
	return u.String(), nil
}

func setIf(q url.Values, k, v string) {
	if v != "" {
		q.Set(k, v)
	}
}
