package vber

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- models, account -----------------------------------------------------------------------

// ModelsService is the model catalogue (public prices anonymously, the account's with a key).
type ModelsService struct{ c *Client }

// List returns the catalogue.
func (s *ModelsService) List(ctx context.Context, p ModelListParams, opts ...RequestOption) (*ModelList, error) {
	q := url.Values{}
	setQ(q, "modality", p.Modality)
	setQ(q, "task_type", p.TaskType)
	setQ(q, "locale", p.Locale)
	return doJSON[ModelList](ctx, s.c, call{method: http.MethodGet, path: "/v1/models", query: q}, opts)
}

// Get returns a model with its input and output schemas.
func (s *ModelsService) Get(ctx context.Context, id string, locale string, opts ...RequestOption) (*ModelDetail, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	setQ(q, "locale", locale)
	return doJSON[ModelDetail](ctx, s.c, call{method: http.MethodGet, path: "/v1/models/" + pid, query: q}, opts)
}

// AccountService reads the calling account.
type AccountService struct{ c *Client }

// Get returns the balance, available amount, every concurrency pool with what is in use and
// queued, and the calling key's limits.
func (s *AccountService) Get(ctx context.Context, opts ...RequestOption) (*Account, error) {
	return doJSON[Account](ctx, s.c, call{method: http.MethodGet, path: "/v1/account"}, opts)
}

func setQ(q url.Values, k, v string) {
	if v != "" {
		q.Set(k, v)
	}
}

// ---- chat, embeddings, compatibility surfaces ---------------------------------------------

// ChatService groups chat endpoints.
type ChatService struct{ Completions *ChatCompletionsService }

// ChatCompletionsService is /v1/chat/completions.
type ChatCompletionsService struct{ c *Client }

// New creates a chat completion.
func (s *ChatCompletionsService) New(ctx context.Context, p ChatCompletionParams, opts ...RequestOption) (*ChatCompletion, error) {
	return doJSON[ChatCompletion](ctx, s.c, call{method: http.MethodPost, path: "/v1/chat/completions", body: p}, opts)
}

// NewStreaming streams a chat completion. Close the stream when done.
func (s *ChatCompletionsService) NewStreaming(ctx context.Context, p ChatCompletionParams, opts ...RequestOption) (*ChatCompletionStream, error) {
	body, err := withStream(p)
	if err != nil {
		return nil, err
	}
	resp, _, meta, cancel, err := s.c.do(ctx, call{method: http.MethodPost, path: "/v1/chat/completions", body: body, stream: true, headers: http.Header{"Accept": {"text/event-stream"}}}, opts)
	if err != nil {
		return nil, err
	}
	return newChatStream(resp, meta, cancel), nil
}

// Quote prices the request (dry_run) without running or charging it.
func (s *ChatCompletionsService) Quote(ctx context.Context, p ChatCompletionParams, opts ...RequestOption) (*Quote, error) {
	return quote(ctx, s.c, "/v1/chat/completions", p, opts)
}

func quote(ctx context.Context, c *Client, path string, p any, opts []RequestOption) (*Quote, error) {
	body, err := dryRun(p)
	if err != nil {
		return nil, err
	}
	return doJSON[Quote](ctx, c, call{method: http.MethodPost, path: path, body: body}, opts)
}

func streamEvents(ctx context.Context, c *Client, path string, p any, opts []RequestOption) (*Stream[StreamEvent], error) {
	body, err := withStream(p)
	if err != nil {
		return nil, err
	}
	resp, _, meta, cancel, err := c.do(ctx, call{method: http.MethodPost, path: path, body: body, stream: true, headers: http.Header{"Accept": {"text/event-stream"}}}, opts)
	if err != nil {
		return nil, err
	}
	return newStream[StreamEvent](resp, meta, cancel), nil
}

// EmbeddingsService is /v1/embeddings.
type EmbeddingsService struct{ c *Client }

// New creates embeddings.
func (s *EmbeddingsService) New(ctx context.Context, p EmbeddingParams, opts ...RequestOption) (*EmbeddingsResponse, error) {
	return doJSON[EmbeddingsResponse](ctx, s.c, call{method: http.MethodPost, path: "/v1/embeddings", body: p}, opts)
}

// Quote prices the request (dry_run).
func (s *EmbeddingsService) Quote(ctx context.Context, p EmbeddingParams, opts ...RequestOption) (*Quote, error) {
	return quote(ctx, s.c, "/v1/embeddings", p, opts)
}

// MessagesService is the Anthropic Messages-compatible endpoint.
type MessagesService struct{ c *Client }

// New creates a message.
func (s *MessagesService) New(ctx context.Context, p MessageParams, opts ...RequestOption) (*Message, error) {
	return doJSON[Message](ctx, s.c, call{method: http.MethodPost, path: "/v1/messages", body: p}, opts)
}

// NewStreaming streams named events (message_start … message_stop).
func (s *MessagesService) NewStreaming(ctx context.Context, p MessageParams, opts ...RequestOption) (*Stream[StreamEvent], error) {
	return streamEvents(ctx, s.c, "/v1/messages", p, opts)
}

// Quote prices the request (dry_run).
func (s *MessagesService) Quote(ctx context.Context, p MessageParams, opts ...RequestOption) (*Quote, error) {
	return quote(ctx, s.c, "/v1/messages", p, opts)
}

// ResponsesService is the OpenAI Responses-compatible endpoint (stateless).
type ResponsesService struct{ c *Client }

// New creates a response.
func (s *ResponsesService) New(ctx context.Context, p ResponseParams, opts ...RequestOption) (*Response, error) {
	return doJSON[Response](ctx, s.c, call{method: http.MethodPost, path: "/v1/responses", body: p}, opts)
}

// NewStreaming streams response.* events.
func (s *ResponsesService) NewStreaming(ctx context.Context, p ResponseParams, opts ...RequestOption) (*Stream[StreamEvent], error) {
	return streamEvents(ctx, s.c, "/v1/responses", p, opts)
}

// Quote prices the request (dry_run).
func (s *ResponsesService) Quote(ctx context.Context, p ResponseParams, opts ...RequestOption) (*Quote, error) {
	return quote(ctx, s.c, "/v1/responses", p, opts)
}

// ---- images, audio ----------------------------------------------------------------------------

// ImagesService is image generation and editing.
type ImagesService struct{ c *Client }

// Generate creates images synchronously.
func (s *ImagesService) Generate(ctx context.Context, p ImageGenerateParams, opts ...RequestOption) (*ImagesResponse, error) {
	return doJSON[ImagesResponse](ctx, s.c, call{method: http.MethodPost, path: "/v1/images/generations", body: p}, opts)
}

// Quote prices a generation (dry_run).
func (s *ImagesService) Quote(ctx context.Context, p ImageGenerateParams, opts ...RequestOption) (*Quote, error) {
	return quote(ctx, s.c, "/v1/images/generations", p, opts)
}

// Edit edits images: URL inputs as JSON, file inputs as multipart.
func (s *ImagesService) Edit(ctx context.Context, p ImageEditParams, opts ...RequestOption) (*ImagesResponse, error) {
	if len(p.ImageFiles) == 0 && p.MaskFile == nil {
		body := Extra{"model": p.Model, "prompt": p.Prompt}
		if len(p.Image) == 1 {
			body["image"] = p.Image[0]
		} else {
			body["image"] = p.Image
		}
		if p.Mask != "" {
			body["mask"] = p.Mask
		}
		addOpt(body, "n", p.N)
		addStr(body, "size", p.Size)
		addStr(body, "response_format", p.ResponseFormat)
		addStr(body, "user", p.User)
		addStr(body, "max_cost", p.MaxCost)
		for k, v := range p.Extra {
			if _, ok := body[k]; !ok {
				body[k] = v
			}
		}
		return doJSON[ImagesResponse](ctx, s.c, call{method: http.MethodPost, path: "/v1/images/edits", body: body}, opts)
	}
	fields := map[string]string{"model": p.Model, "prompt": p.Prompt, "size": p.Size, "response_format": p.ResponseFormat, "user": p.User, "max_cost": p.MaxCost}
	if p.N != nil {
		fields["n"] = strconv.Itoa(*p.N)
	}
	files := map[string][]FileData{"image": p.ImageFiles}
	if p.MaskFile != nil {
		files["mask"] = []FileData{*p.MaskFile}
	}
	raw, ctype, err := multipartBody(fields, p.Extra, files)
	if err != nil {
		return nil, err
	}
	return doJSON[ImagesResponse](ctx, s.c, call{method: http.MethodPost, path: "/v1/images/edits", raw: raw, ctype: ctype}, opts)
}

func addOpt[T any](m Extra, k string, v *T) {
	if v != nil {
		m[k] = *v
	}
}

func addStr(m Extra, k, v string) {
	if v != "" {
		m[k] = v
	}
}

// multipartBody encodes text fields, extra members and file parts.
func multipartBody(fields map[string]string, extra Extra, files map[string][]FileData) ([]byte, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if fields[k] != "" {
			if err := w.WriteField(k, fields[k]); err != nil {
				return nil, "", err
			}
		}
	}
	for k, v := range extra {
		if _, taken := fields[k]; taken {
			continue
		}
		var s string
		switch x := v.(type) {
		case string:
			s = x
		default:
			b, err := json.Marshal(x)
			if err != nil {
				return nil, "", err
			}
			s = string(b)
		}
		if err := w.WriteField(k, s); err != nil {
			return nil, "", err
		}
	}
	names := make([]string, 0, len(files))
	for k := range files {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, name := range names {
		for i, f := range files[name] {
			filename := f.Filename
			if filename == "" {
				filename = fmt.Sprintf("%s-%d", name, i+1)
			}
			h := make(textproto.MIMEHeader)
			h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, name, strings.ReplaceAll(filename, `"`, "")))
			ct := f.ContentType
			if ct == "" {
				ct = "application/octet-stream"
			}
			h.Set("Content-Type", ct)
			part, err := w.CreatePart(h)
			if err != nil {
				return nil, "", err
			}
			if _, err := io.Copy(part, f.Reader); err != nil {
				return nil, "", err
			}
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

// AudioService groups speech and transcription.
type AudioService struct {
	Speech         *SpeechService
	Transcriptions *TranscriptionsService
}

// SpeechService is /v1/audio/speech.
type SpeechService struct{ c *Client }

// New synthesises speech; the charge is Meta.Cost (X-Cost). Close the result.
func (s *SpeechService) New(ctx context.Context, p SpeechParams, opts ...RequestOption) (*BinaryResponse, error) {
	resp, _, meta, cancel, err := s.c.do(ctx, call{method: http.MethodPost, path: "/v1/audio/speech", body: p, stream: true, headers: http.Header{"Accept": {"audio/*"}}}, opts)
	if err != nil {
		return nil, err
	}
	return newBinary(ctx, resp, meta, cancel), nil
}

// Quote prices a synthesis (dry_run).
func (s *SpeechService) Quote(ctx context.Context, p SpeechParams, opts ...RequestOption) (*Quote, error) {
	return quote(ctx, s.c, "/v1/audio/speech", p, opts)
}

// TranscriptionsService is /v1/audio/transcriptions.
type TranscriptionsService struct{ c *Client }

// New transcribes audio (json or verbose_json formats). Use NewText for text, srt and vtt.
func (s *TranscriptionsService) New(ctx context.Context, p TranscriptionParams, opts ...RequestOption) (*TranscriptionResponse, error) {
	raw, ctype, err := transcriptionBody(p)
	if err != nil {
		return nil, err
	}
	return doJSON[TranscriptionResponse](ctx, s.c, call{method: http.MethodPost, path: "/v1/audio/transcriptions", raw: raw, ctype: ctype}, opts)
}

// NewText transcribes audio into plain text (response_format text, srt or vtt; default text).
func (s *TranscriptionsService) NewText(ctx context.Context, p TranscriptionParams, opts ...RequestOption) (string, error) {
	if p.ResponseFormat == "" {
		p.ResponseFormat = "text"
	}
	raw, ctype, err := transcriptionBody(p)
	if err != nil {
		return "", err
	}
	_, body, _, _, err := s.c.do(ctx, call{method: http.MethodPost, path: "/v1/audio/transcriptions", raw: raw, ctype: ctype}, opts)
	return string(body), err
}

func transcriptionBody(p TranscriptionParams) ([]byte, string, error) {
	fields := map[string]string{"model": p.Model, "language": p.Language, "prompt": p.Prompt, "response_format": p.ResponseFormat, "user": p.User, "max_cost": p.MaxCost}
	if p.Temperature != nil {
		fields["temperature"] = strconv.FormatFloat(*p.Temperature, 'f', -1, 64)
	}
	return multipartBody(fields, p.Extra, map[string][]FileData{"file": {p.File}})
}

// ---- binary results -----------------------------------------------------------------------------

// BinaryResponse is a streamed binary body (speech audio, a downloaded result). Close it.
type BinaryResponse struct {
	Body        io.ReadCloser
	ContentType string
	// URL the bytes came from.
	URL    string
	meta   ResponseMeta
	cancel context.CancelFunc
}

// transferBody gives a transfer cut off mid-way the SDK's connection error, and one the caller
// canceled the context's own.
type transferBody struct {
	io.ReadCloser
	ctx context.Context
	key string // the Idempotency-Key of a POST
}

func (b *transferBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	switch {
	case err == nil, errors.Is(err, io.EOF), errors.Is(err, http.ErrBodyReadAfterClose):
		return n, err
	case b.ctx.Err() != nil:
		return n, b.ctx.Err()
	}
	return n, &ConnectionError{Timeout: isTimeout(err), Err: err, IdempotencyKey: b.key}
}

func newBinary(ctx context.Context, resp *http.Response, meta ResponseMeta, cancel context.CancelFunc) *BinaryResponse {
	return &BinaryResponse{Body: &transferBody{ReadCloser: resp.Body, ctx: ctx, key: meta.IdempotencyKey}, ContentType: resp.Header.Get("Content-Type"), URL: resp.Request.URL.String(), meta: meta, cancel: cancel}
}

// Meta returns the transport facts (Cost for speech).
func (b *BinaryResponse) Meta() ResponseMeta { return b.meta }

// Bytes reads the whole body and closes it.
func (b *BinaryResponse) Bytes() ([]byte, error) {
	data, err := io.ReadAll(b.Body)
	if cerr := b.Close(); err == nil {
		err = cerr
	}
	return data, err
}

// WriteTo streams the body to w and closes it.
func (b *BinaryResponse) WriteTo(w io.Writer) (int64, error) {
	n, err := io.Copy(w, b.Body)
	if cerr := b.Close(); err == nil {
		err = cerr
	}
	return n, err
}

// Close releases the connection.
func (b *BinaryResponse) Close() error {
	err := b.Body.Close()
	if b.cancel != nil {
		b.cancel()
	}
	return err
}

// download fetches a result URL without the API key or default headers.
func (c *Client) download(ctx context.Context, rawURL string, opts []RequestOption) (*BinaryResponse, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("vber: refusing to download %q", rawURL)
	}
	resp, _, meta, cancel, err := c.do(ctx, call{method: http.MethodGet, path: rawURL, external: true, stream: true}, opts)
	if err != nil {
		return nil, err
	}
	return newBinary(ctx, resp, meta, cancel), nil
}

// saveTo writes the body to a temporary file beside path and renames it once complete, so a
// transfer that fails leaves neither a partial file nor a damaged earlier one.
func saveTo(b *BinaryResponse, path string) (int64, error) {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target // replace the file, not the link to it
	}
	old, err := os.Stat(path)
	exists := err == nil
	if exists && !old.Mode().IsRegular() { // a device or a pipe cannot be replaced
		f, err := os.OpenFile(path, os.O_WRONLY, 0)
		if err != nil {
			_ = b.Close()
			return 0, err
		}
		return writeAndClose(b, f)
	}
	tmp := filepath.Join(filepath.Dir(path), ".vber-"+newIdempotencyKey()+".part")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		if exists && errors.Is(err, fs.ErrPermission) {
			// A directory that lets nobody create a file in it, holding a file that can be
			// written: write that file in place (a transfer cut off then leaves it partial).
			if in, ierr := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0); ierr == nil {
				return writeAndClose(b, in)
			}
		}
		_ = b.Close()
		return 0, err
	}
	n, err := writeAndClose(b, f)
	if err == nil && exists {
		err = os.Chmod(tmp, old.Mode().Perm())
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return n, err
}

func writeAndClose(b *BinaryResponse, f *os.File) (int64, error) {
	n, err := b.WriteTo(f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return n, err
}

// ---- tasks ----------------------------------------------------------------------------------

// TasksService is the unified asynchronous task API.
type TasksService struct{ c *Client }

// New creates a task. It starts at once when its concurrency pool has a free slot; otherwise it is
// accepted as queued with a QueuePosition and starts in order. A full queue returns an error
// matching ErrQueueFull (nothing created or charged). WithWait(d) blocks up to d (≤ 60 s) for it to
// finish.
func (s *TasksService) New(ctx context.Context, p TaskCreateParams, opts ...RequestOption) (*Task, error) {
	return doJSON[Task](ctx, s.c, call{method: http.MethodPost, path: "/v1/tasks", body: p}, opts)
}

// Quote returns what the task would authorize (dry_run); nothing runs or is charged.
func (s *TasksService) Quote(ctx context.Context, p TaskCreateParams, opts ...RequestOption) (*Quote, error) {
	return quote(ctx, s.c, "/v1/tasks", p, opts)
}

// Get retrieves a task.
func (s *TasksService) Get(ctx context.Context, id string, opts ...RequestOption) (*Task, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	return doJSON[Task](ctx, s.c, call{method: http.MethodGet, path: "/v1/tasks/" + pid}, opts)
}

// List returns one page of tasks, newest first.
func (s *TasksService) List(ctx context.Context, p TaskListParams, opts ...RequestOption) (*TaskList, error) {
	q := url.Values{}
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	setQ(q, "cursor", p.Cursor)
	setQ(q, "status", string(p.Status))
	setQ(q, "model", p.Model)
	if p.CreatedAfter > 0 {
		q.Set("created_after", strconv.FormatInt(p.CreatedAfter, 10))
	}
	if p.CreatedBefore > 0 {
		q.Set("created_before", strconv.FormatInt(p.CreatedBefore, 10))
	}
	return doJSON[TaskList](ctx, s.c, call{method: http.MethodGet, path: "/v1/tasks", query: q}, opts)
}

// ListAll iterates every task across pages, fetching lazily:
//
//	for task, err := range client.Tasks.ListAll(ctx, vber.TaskListParams{Limit: 50}) { ... }
func (s *TasksService) ListAll(ctx context.Context, p TaskListParams, opts ...RequestOption) iter.Seq2[*Task, error] {
	return func(yield func(*Task, error) bool) {
		for {
			page, err := s.List(ctx, p, opts...)
			if err != nil {
				yield(nil, err)
				return
			}
			for _, t := range page.Data {
				if !yield(t, nil) {
					return
				}
			}
			if page.NextCursor == nil || *page.NextCursor == "" {
				return
			}
			p.Cursor = *page.NextCursor
		}
	}
}

// Cancel cancels a task that is still queued: it never starts, its authorized amount is released
// in full and nothing is charged; it returns the canceled task (also when it was canceled already).
// A task that has started (processing) or finished returns an *APIError matching
// ErrTaskNotCancellable (409 task_not_cancellable) and is not affected.
func (s *TasksService) Cancel(ctx context.Context, id string, opts ...RequestOption) (*Task, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	return doJSON[Task](ctx, s.c, call{method: http.MethodPost, path: "/v1/tasks/" + pid + "/cancel"}, opts)
}

// WaitOptions tunes polling. Zero values mean: MaxWait 10 min, PollInterval 1 s, MaxPollInterval 10 s.
type WaitOptions struct {
	MaxWait         time.Duration
	PollInterval    time.Duration
	MaxPollInterval time.Duration
	// OnUpdate is called with every state seen while waiting, the first one included: show Status,
	// and QueuePosition while the task is queued. It runs on the waiting goroutine.
	OnUpdate func(*Task)
}

func (o WaitOptions) norm() WaitOptions {
	if o.MaxWait <= 0 {
		o.MaxWait = 10 * time.Minute
	}
	if o.PollInterval <= 0 {
		o.PollInterval = time.Second
	}
	if o.MaxPollInterval < o.PollInterval {
		o.MaxPollInterval = max(10*time.Second, o.PollInterval)
	}
	return o
}

// Wait polls until the task is terminal (succeeded, failed or canceled) and returns it. A queued
// task is waited for like a running one (OnUpdate sees its QueuePosition). After MaxWait it returns
// a *WaitTimeoutError and the task carries on: cancel it if it is no longer wanted (free while queued).
//
// A poll that fails on the connection, a timeout, 408, 429 or any 5xx does not end the wait, unless
// 5 minutes pass without a good answer: then its error is returned. Every error names the task
// (TaskID) and comes with the last state seen, nil when there is none.
func (s *TasksService) Wait(ctx context.Context, id string, w WaitOptions, opts ...RequestOption) (*Task, error) {
	if _, err := pathID(id); err != nil {
		return nil, err
	}
	w = w.norm()
	return s.waitTask(ctx, id, nil, w, time.Now().Add(w.MaxWait), opts)
}

// maxPollRetryDelay caps the delay after a failed poll, a longer Retry-After included.
const maxPollRetryDelay = 30 * time.Second

// waitTask polls the task until it is terminal. t is the state known so far; nil polls at once.
func (s *TasksService) waitTask(ctx context.Context, id string, t *Task, w WaitOptions, deadline time.Time, opts []RequestOption) (*Task, error) {
	grace := s.c.cfg.pollGrace
	interval := w.PollInterval
	lastGood := time.Now()
	var lastErr error
	if t != nil && w.OnUpdate != nil {
		w.OnUpdate(t)
	}
	for t == nil || !t.Status.Terminal() {
		giveUp := lastGood.Add(grace)
		if t != nil || lastErr != nil {
			left := time.Until(deadline)
			if left <= 0 {
				last := t
				if last == nil {
					last = &Task{ID: id}
				}
				return t, &WaitTimeoutError{Task: last, TaskID: id}
			}
			delay := interval
			if lastErr != nil {
				if time.Until(giveUp) <= 0 {
					return t, lastErr
				}
				var e *APIError
				if errors.As(lastErr, &e) {
					delay = max(delay, e.RetryAfter)
				}
				delay = min(delay, maxPollRetryDelay, time.Until(giveUp))
			}
			if err := sleepCtx(ctx, min(delay, left)); err != nil {
				return t, withTaskID(err, id)
			}
			interval = min(w.MaxPollInterval, time.Duration(float64(interval)*1.5))
		}
		next, err := s.poll(ctx, id, deadline, giveUp, grace/30, opts)
		if err != nil {
			err = withTaskID(err, id)
			if ctx.Err() != nil || !transient(err) {
				return t, err
			}
			lastErr = err
			continue
		}
		t, lastErr, lastGood = next, nil, time.Now()
		if w.OnUpdate != nil {
			w.OnUpdate(t)
		}
	}
	return t, nil
}

// poll reads the task. A stalled poll does not outlive the wait: it is cut at deadline or giveUp,
// whichever is first, but always has the time atLeast.
func (s *TasksService) poll(ctx context.Context, id string, deadline, giveUp time.Time, atLeast time.Duration, opts []RequestOption) (*Task, error) {
	end := deadline
	if giveUp.Before(end) {
		end = giveUp
	}
	if floor := time.Now().Add(atLeast); end.Before(floor) {
		end = floor
	}
	pctx, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	t, err := s.Get(pctx, id, opts...)
	if err != nil && ctx.Err() == nil && pctx.Err() != nil {
		return nil, &ConnectionError{Timeout: true, Err: pctx.Err()}
	}
	return t, err
}

// Run creates the task and returns it once succeeded: Prefer: wait first, then polling (OnUpdate
// sees every state, a queued one with its QueuePosition). It returns a *TaskFailedError for failed
// / canceled (Code "queue_timeout" when it never started: not charged) and a *WaitTimeoutError after
// MaxWait, leaving the task running or queued. Failed polls are treated as by Wait. Once the task
// exists it is returned with every error: pick it up with Wait instead of running it again.
func (s *TasksService) Run(ctx context.Context, p TaskCreateParams, w WaitOptions, opts ...RequestOption) (*Task, error) {
	w = w.norm()
	deadline := time.Now().Add(w.MaxWait)
	create := append([]RequestOption{WithWait(min(60*time.Second, max(time.Second, w.MaxWait)))}, opts...)
	t, err := s.New(ctx, p, create...)
	if err != nil {
		return nil, err
	}
	// Polls must not reuse a caller's Idempotency-Key option; GETs never carry one anyway.
	if t, err = s.waitTask(ctx, t.ID, t, w, deadline, opts); err != nil {
		return t, err
	}
	if t.Status != TaskSucceeded {
		return t, &TaskFailedError{Task: t, TaskID: t.ID}
	}
	return t, nil
}

var thumbRe = regexp.MustCompile(`thumbnail|last_frame|preview|cover`)

// OutputURLs lists every result URL of the task output once: the main artefact first, previews last.
func (t *Task) OutputURLs() []string {
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			l := strings.ToLower(x)
			if (strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "http://")) && !slices.Contains(out, x) {
				out = append(out, x)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool {
				ri, rj := thumbRe.MatchString(keys[i]), thumbRe.MatchString(keys[j])
				if ri != rj {
					return !ri
				}
				return keys[i] < keys[j]
			})
			for _, k := range keys {
				walk(x[k])
			}
		}
	}
	walk(t.Output)
	return out
}

// Download streams a result file of a succeeded task (index into OutputURLs). The API key never
// reaches the CDN. Close the result.
func (s *TasksService) Download(ctx context.Context, t *Task, index int, opts ...RequestOption) (*BinaryResponse, error) {
	if t.Status != TaskSucceeded {
		return nil, fmt.Errorf("vber: task %s is %s; only succeeded tasks have results", t.ID, t.Status)
	}
	urls := t.OutputURLs()
	if index < 0 || index >= len(urls) {
		return nil, fmt.Errorf("vber: task %s has no result file at index %d", t.ID, index)
	}
	return s.c.download(ctx, urls[index], opts)
}

// DownloadTo writes the main result file of a succeeded task to path; returns the bytes written.
// The file appears only once it is complete: a download cut off leaves path as it was.
func (s *TasksService) DownloadTo(ctx context.Context, t *Task, path string, opts ...RequestOption) (int64, error) {
	b, err := s.Download(ctx, t, 0, opts...)
	if err != nil {
		return 0, err
	}
	return saveTo(b, path)
}

// ---- videos ---------------------------------------------------------------------------------

// VideosService is the OpenAI Videos-compatible API; every video is a task.
type VideosService struct{ c *Client }

// New creates a video (WithWait to block up to 60 s).
func (s *VideosService) New(ctx context.Context, p VideoCreateParams, opts ...RequestOption) (*Video, error) {
	if p.InputReferenceFile != nil {
		fields := map[string]string{"model": p.Model, "prompt": p.Prompt, "seconds": p.Seconds, "size": p.Size, "webhook_url": p.WebhookURL, "user": p.User, "max_cost": p.MaxCost}
		extra := Extra{}
		for k, v := range p.Extra {
			extra[k] = v
		}
		if len(p.Metadata) > 0 {
			extra["metadata"] = p.Metadata
		}
		raw, ctype, err := multipartBody(fields, extra, map[string][]FileData{"input_reference": {*p.InputReferenceFile}})
		if err != nil {
			return nil, err
		}
		return doJSON[Video](ctx, s.c, call{method: http.MethodPost, path: "/v1/videos", raw: raw, ctype: ctype}, opts)
	}
	return doJSON[Video](ctx, s.c, call{method: http.MethodPost, path: "/v1/videos", body: p}, opts)
}

// Quote prices a video (dry_run).
func (s *VideosService) Quote(ctx context.Context, p VideoCreateParams, opts ...RequestOption) (*Quote, error) {
	return quote(ctx, s.c, "/v1/videos", p, opts)
}

// Get retrieves a video.
func (s *VideosService) Get(ctx context.Context, id string, opts ...RequestOption) (*Video, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	return doJSON[Video](ctx, s.c, call{method: http.MethodGet, path: "/v1/videos/" + pid}, opts)
}

// List returns one page of videos.
func (s *VideosService) List(ctx context.Context, p VideoListParams, opts ...RequestOption) (*VideoList, error) {
	q := url.Values{}
	setQ(q, "after", p.After)
	setQ(q, "order", p.Order)
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	return doJSON[VideoList](ctx, s.c, call{method: http.MethodGet, path: "/v1/videos", query: q}, opts)
}

// ListAll iterates every video across pages.
func (s *VideosService) ListAll(ctx context.Context, p VideoListParams, opts ...RequestOption) iter.Seq2[*Video, error] {
	return func(yield func(*Video, error) bool) {
		for {
			page, err := s.List(ctx, p, opts...)
			if err != nil {
				yield(nil, err)
				return
			}
			for _, v := range page.Data {
				if !yield(v, nil) {
					return
				}
			}
			if !page.HasMore || page.LastID == nil {
				return
			}
			p.After = *page.LastID
		}
	}
}

// Delete removes a finished video's files, or cancels one still queued (not charged). A video that
// has started (in_progress) returns an error matching ErrTaskNotCancellable until it completes.
func (s *VideosService) Delete(ctx context.Context, id string, opts ...RequestOption) (*VideoDeleted, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	return doJSON[VideoDeleted](ctx, s.c, call{method: http.MethodDelete, path: "/v1/videos/" + pid}, opts)
}

// DownloadContent streams the MP4 ("" or "video") or the "thumbnail". The SDK follows the redirect
// to the CDN itself, without the API key. Close the result.
func (s *VideosService) DownloadContent(ctx context.Context, id string, variant string, opts ...RequestOption) (*BinaryResponse, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	q := url.Values{}
	if variant != "" && variant != "video" {
		q.Set("variant", variant)
	}
	target, status, err := s.c.contentRedirect(ctx, "/v1/videos/"+pid+"/content", q, opts)
	if err != nil {
		return nil, err
	}
	if target == "" {
		return nil, &APIError{Status: status, Message: "expected a redirect to the video file", class: ErrNotFound}
	}
	return s.c.download(ctx, target, opts)
}

// contentRedirect asks a /content endpoint for its redirect and returns the absolute URL it names
// ("" when the answer carries no Location) with the status answered.
func (c *Client) contentRedirect(ctx context.Context, path string, q url.Values, opts []RequestOption) (string, int, error) {
	resp, _, _, _, err := c.do(ctx, call{method: http.MethodGet, path: path, query: q, redirect: true}, opts)
	if err != nil {
		return "", 0, err
	}
	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", resp.StatusCode, nil
	}
	base, _ := url.Parse(c.cfg.baseURL + "/")
	target, err := base.Parse(loc)
	if err != nil {
		return "", resp.StatusCode, fmt.Errorf("vber: bad redirect %q: %w", loc, err)
	}
	return target.String(), resp.StatusCode, nil
}

// ---- files ----------------------------------------------------------------------------------

// FilesService registers and uploads input files, and manages the account's asset library.
type FilesService struct{ c *Client }

// New registers a file and returns its pre-signed upload instructions (Upload). With Purpose
// FilePurposeLibrary (which needs SHA256) a file the library already holds comes back as it is,
// without Upload: there is nothing to send. A library with no room for the file returns an error
// matching ErrBadRequest with Param "size".
func (s *FilesService) New(ctx context.Context, p FileCreateParams, opts ...RequestOption) (*File, error) {
	return doJSON[File](ctx, s.c, call{method: http.MethodPost, path: "/v1/files", body: p}, opts)
}

// Get retrieves a file.
func (s *FilesService) Get(ctx context.Context, id string, opts ...RequestOption) (*File, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	return doJSON[File](ctx, s.c, call{method: http.MethodGet, path: "/v1/files/" + pid}, opts)
}

// List returns one page of the asset library, newest first.
func (s *FilesService) List(ctx context.Context, p FileListParams, opts ...RequestOption) (*FileList, error) {
	q := url.Values{}
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	setQ(q, "cursor", p.Cursor)
	if p.Folder != nil {
		q.Set("folder", *p.Folder)
	}
	if p.Recursive {
		q.Set("recursive", "true")
	}
	setQ(q, "type", p.Type)
	setQ(q, "tag", p.Tag)
	setQ(q, "q", p.Q)
	return doJSON[FileList](ctx, s.c, call{method: http.MethodGet, path: "/v1/files", query: q}, opts)
}

// ListAll iterates every file of the asset library across pages, fetching lazily:
//
//	for file, err := range client.Files.ListAll(ctx, vber.FileListParams{Folder: vber.Ptr("characters")}) { ... }
func (s *FilesService) ListAll(ctx context.Context, p FileListParams, opts ...RequestOption) iter.Seq2[*File, error] {
	return func(yield func(*File, error) bool) {
		for {
			page, err := s.List(ctx, p, opts...)
			if err != nil {
				yield(nil, err)
				return
			}
			for _, f := range page.Data {
				if !yield(f, nil) {
					return
				}
			}
			if page.NextCursor == nil || *page.NextCursor == "" {
				return
			}
			p.Cursor = *page.NextCursor
		}
	}
}

// Update renames, moves (Folder; Ptr("") is the top level) or re-tags a library file.
func (s *FilesService) Update(ctx context.Context, id string, p FileUpdateParams, opts ...RequestOption) (*File, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	return doJSON[File](ctx, s.c, call{method: http.MethodPatch, path: "/v1/files/" + pid, body: p}, opts)
}

// Delete deletes a file and its content at once.
func (s *FilesService) Delete(ctx context.Context, id string, opts ...RequestOption) (*FileDeleted, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	return doJSON[FileDeleted](ctx, s.c, call{method: http.MethodDelete, path: "/v1/files/" + pid}, opts)
}

// Usage returns what the asset library holds against what it may hold, with its folders, and
// whether the account has opened it (Enabled). While it is not open, MinPaid is the total the
// account must have paid before it can open it, Paid what it has paid so far and Eligible whether
// Enable would succeed now.
func (s *FilesService) Usage(ctx context.Context, opts ...RequestOption) (*FileUsage, error) {
	return doJSON[FileUsage](ctx, s.c, call{method: http.MethodGet, path: "/v1/files/usage"}, opts)
}

// Enable opens the account's asset library; nothing can be added to it before. It is done once per
// account and is free; opening an open library changes nothing. An account that has not paid
// MinPaid in total yet is refused with ErrBadRequest (code invalid_parameter) and a message that
// names both amounts. Upload never opens the library for you.
func (s *FilesService) Enable(ctx context.Context, opts ...RequestOption) (*FileUsage, error) {
	return doJSON[FileUsage](ctx, s.c, call{method: http.MethodPost, path: "/v1/files/enable"}, opts)
}

// DownloadContent streams the content of a library file. The API answers with a redirect to a
// short-lived storage link; the SDK follows it itself, without the API key. Close the result.
func (s *FilesService) DownloadContent(ctx context.Context, id string, opts ...RequestOption) (*BinaryResponse, error) {
	pid, err := pathID(id)
	if err != nil {
		return nil, err
	}
	target, status, err := s.c.contentRedirect(ctx, "/v1/files/"+pid+"/content", nil, opts)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound && apiErr.Code == "" {
			// A 404 without the API's own error: name what is missing.
			return nil, &APIError{Status: apiErr.Status, Message: "no content for this file", RequestID: apiErr.RequestID, Header: apiErr.Header, class: ErrNotFound}
		}
		return nil, err
	}
	if target == "" {
		return nil, &APIError{Status: status, Message: "expected a redirect to the file, got HTTP " + strconv.Itoa(status)}
	}
	return s.c.download(ctx, target, opts)
}

// Upload registers the bytes (with their SHA-256), PUTs them to the pre-signed URL without the API
// key and waits until the file is ready (up to 60 s). Pass *File.URL (or File.ID) to any URL input
// parameter. The file is a one-off input that expires; UploadWith uploads to the asset library.
func (s *FilesService) Upload(ctx context.Context, filename, contentType string, data []byte, opts ...RequestOption) (*File, error) {
	return s.UploadWith(ctx, FileUploadParams{Filename: filename, ContentType: contentType, Data: data}, opts...)
}

// UploadWith is Upload with the asset library options. With Purpose FilePurposeLibrary the file is
// kept (in Folder, with Tags) until it is deleted, and bytes the library already holds are not sent
// again: that file is returned.
func (s *FilesService) UploadWith(ctx context.Context, p FileUploadParams, opts ...RequestOption) (*File, error) {
	if p.ContentType == "" {
		return nil, errors.New("vber: Upload needs a content type (e.g. image/png)")
	}
	sum := sha256.Sum256(p.Data)
	f, err := s.New(ctx, FileCreateParams{
		Filename: p.Filename, ContentType: p.ContentType, Size: int64(len(p.Data)), SHA256: hex.EncodeToString(sum[:]),
		Purpose: p.Purpose, Folder: p.Folder, Tags: p.Tags,
	}, opts...)
	if err != nil {
		return nil, err
	}
	switch {
	case f.Upload != nil:
		h := http.Header{}
		for k, v := range f.Upload.Headers {
			h.Set(k, v)
		}
		if _, _, _, _, err := s.c.do(ctx, call{method: f.Upload.Method, path: f.Upload.URL, raw: p.Data, headers: h, external: true}, opts); err != nil {
			return nil, err
		}
	case p.Purpose != FilePurposeLibrary:
		return nil, errors.New("vber: the file has no upload instructions")
	case f.Status == "ready":
		// The library already holds these bytes: there is nothing to send or to wait for.
		return f, nil
	}
	deadline := time.Now().Add(60 * time.Second)
	interval := 250 * time.Millisecond
	for {
		cur, err := s.Get(ctx, f.ID, opts...)
		if err != nil {
			return nil, err
		}
		switch cur.Status {
		case "ready":
			return cur, nil
		case "rejected":
			return cur, fmt.Errorf("%w: file %s failed validation", ErrFileRejected, cur.ID)
		}
		if time.Now().After(deadline) {
			return cur, fmt.Errorf("vber: file %s is still %s after the wait", cur.ID, cur.Status)
		}
		if err := sleepCtx(ctx, interval); err != nil {
			return nil, err
		}
		interval = min(2*time.Second, interval*2)
	}
}
