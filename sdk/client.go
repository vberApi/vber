// Package vber is the official Go SDK for the vber.ai API: chat, embeddings, images, audio,
// video and asynchronous tasks behind one key.
//
//	client, err := vber.NewClient() // VBER_API_KEY from the environment
//	task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{
//		Model: "seedance-2-5",
//		Input: map[string]any{"prompt": "A red fox running through snow"},
//	})
//	_, err = client.Tasks.DownloadTo(ctx, task, "fox.mp4")
package vber

import (
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// DefaultBaseURL is the production API origin.
const DefaultBaseURL = "https://api.vber.ai"

// Client is the vber.ai API client. It is safe for concurrent use.
type Client struct {
	Models     *ModelsService
	Chat       *ChatService
	Embeddings *EmbeddingsService
	Images     *ImagesService
	Audio      *AudioService
	Tasks      *TasksService
	Videos     *VideosService
	Files      *FilesService
	Account    *AccountService
	Messages   *MessagesService
	Responses  *ResponsesService
	Webhooks   *WebhooksService

	cfg config
}

type config struct {
	apiKey        string
	anonymous     bool
	baseURL       string
	timeout       time.Duration
	maxRetries    int
	maxRetryDelay time.Duration
	headers       http.Header
	httpClient    *http.Client
	webhookSecret []string
	// pollGrace is how long a wait goes on without one good poll (shorter in tests).
	pollGrace time.Duration
}

// Option configures a Client.
type Option func(*config)

// WithAPIKey sets the API key (default: VBER_API_KEY).
func WithAPIKey(key string) Option { return func(c *config) { c.apiKey = strings.TrimSpace(key) } }

// WithAnonymous sends no key: only the public catalogue (Models) can be called.
func WithAnonymous() Option { return func(c *config) { c.anonymous = true } }

// WithBaseURL sets the API origin, with or without /v1 (default: VBER_BASE_URL, then DefaultBaseURL).
func WithBaseURL(u string) Option { return func(c *config) { c.baseURL = u } }

// WithTimeout bounds one attempt of a buffered call, reading its body included (default 10
// minutes). Streams and downloads are bounded by the context instead.
func WithTimeout(d time.Duration) Option { return func(c *config) { c.timeout = d } }

// WithMaxRetries sets the automatic retries after connection errors, timeouts, 429 and 503 (default 2);
// 0 also turns off the wait, up to 10 minutes, for a request answered 409 request_in_progress.
func WithMaxRetries(n int) Option { return func(c *config) { c.maxRetries = n } }

// WithMaxRetryDelay is the longest Retry-After waited out automatically (default 60 s); a longer
// one is returned at once as an *APIError with RetryAfter set.
func WithMaxRetryDelay(d time.Duration) Option { return func(c *config) { c.maxRetryDelay = d } }

// WithHeader adds a header to every API request (never to result downloads).
func WithHeader(key, value string) Option { return func(c *config) { c.headers.Set(key, value) } }

// WithHTTPClient sets the underlying *http.Client (proxies, instrumentation, tests). Its redirect
// policy is replaced for API calls: the SDK follows redirects to result files itself, without the key.
func WithHTTPClient(h *http.Client) Option { return func(c *config) { c.httpClient = h } }

// WithWebhookSecret sets the signing secret(s) of Client.Webhooks (default: VBER_WEBHOOK_SECRET).
func WithWebhookSecret(secrets ...string) Option {
	return func(c *config) { c.webhookSecret = secrets }
}

// NewClient builds a client from options and the environment.
func NewClient(opts ...Option) (*Client, error) {
	cfg := config{
		apiKey:        strings.TrimSpace(os.Getenv("VBER_API_KEY")),
		baseURL:       os.Getenv("VBER_BASE_URL"),
		timeout:       10 * time.Minute,
		maxRetries:    2,
		maxRetryDelay: 60 * time.Second,
		headers:       http.Header{},
		pollGrace:     5 * time.Minute,
	}
	if s := os.Getenv("VBER_WEBHOOK_SECRET"); s != "" {
		cfg.webhookSecret = []string{s}
	}
	for _, o := range opts {
		o(&cfg)
	}
	if cfg.anonymous {
		cfg.apiKey = ""
	} else if cfg.apiKey == "" {
		return nil, errors.New("vber: missing API key: use WithAPIKey or set VBER_API_KEY (WithAnonymous for catalogue calls)")
	}
	if cfg.baseURL == "" {
		cfg.baseURL = DefaultBaseURL
	}
	cfg.baseURL = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(cfg.baseURL), "/"), "/v1")
	if u, err := url.Parse(cfg.baseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("vber: invalid base URL " + cfg.baseURL)
	}
	if cfg.httpClient == nil {
		cfg.httpClient = &http.Client{}
	}
	c := &Client{cfg: cfg}
	c.Models = &ModelsService{c}
	c.Chat = &ChatService{Completions: &ChatCompletionsService{c}}
	c.Embeddings = &EmbeddingsService{c}
	c.Images = &ImagesService{c}
	c.Audio = &AudioService{Speech: &SpeechService{c}, Transcriptions: &TranscriptionsService{c}}
	c.Tasks = &TasksService{c}
	c.Videos = &VideosService{c}
	c.Files = &FilesService{c}
	c.Account = &AccountService{c}
	c.Messages = &MessagesService{c}
	c.Responses = &ResponsesService{c}
	c.Webhooks = &WebhooksService{secrets: cfg.webhookSecret}
	return c, nil
}

// BaseURL returns the resolved API origin (without /v1).
func (c *Client) BaseURL() string { return c.cfg.baseURL }
