#![doc = include_str!("../README.md")]
#![warn(missing_debug_implementations)]

mod error;
mod money;
mod multipart;
mod outputs;
mod params;
mod request;
mod resources;
mod streaming;
mod time;
mod types;
mod webhooks;

#[cfg(test)]
mod resilience_tests;

use std::sync::Arc;
use std::time::Duration;

pub use error::{ApiError, Error, ErrorDetails, ErrorKind, Result};
pub use money::{format_usd, to_nano_usd};
pub use outputs::{DownloadError, OutputFile, SavedFile};
pub use params::*;
pub use resources::*;
pub use streaming::{ChatCompletionStream, ServerSentEvent, SseParser, Stream, StreamItem};
pub use types::*;
pub use webhooks::{
    DEFAULT_TOLERANCE, SIGNATURE_HEADER, VerifyOptions, Webhooks, sign_webhook, verify_webhook,
};

/// The `reqwest` this SDK is built on: its types in [`ClientBuilder::http_client`] and
/// [`Webhooks::verify_headers`] need no separate, version-matched dependency.
pub use reqwest;

/// The version of this SDK.
pub const VERSION: &str = env!("CARGO_PKG_VERSION");

/// The production API origin.
pub const DEFAULT_BASE_URL: &str = "https://api.vber.ai";

/// Adjusts the calls of one resource: `client.tasks().with_options(RequestOptions::new().wait(…))`.
#[derive(Debug, Clone, Default)]
pub struct RequestOptions {
    pub(crate) idempotency_key: Option<String>,
    pub(crate) timeout: Option<Duration>,
    pub(crate) max_retries: Option<u32>,
    pub(crate) headers: Vec<(String, String)>,
    pub(crate) wait: Option<u32>,
}

impl RequestOptions {
    /// No adjustment.
    pub fn new() -> RequestOptions {
        RequestOptions::default()
    }

    /// The `Idempotency-Key` of the next POST (default: generated per call, reused by its retries).
    /// Give each distinct operation its own key: a key reused with another body is refused.
    pub fn idempotency_key(mut self, key: impl Into<String>) -> Self {
        self.idempotency_key = Some(key.into());
        self
    }

    /// Bounds one attempt of a buffered call.
    pub fn timeout(mut self, d: Duration) -> Self {
        self.timeout = Some(d);
        self
    }

    /// Overrides the client's retry count.
    pub fn max_retries(mut self, n: u32) -> Self {
        self.max_retries = Some(n);
        self
    }

    /// Adds a header.
    pub fn header(mut self, key: impl Into<String>, value: impl Into<String>) -> Self {
        self.headers.push((key.into(), value.into()));
        self
    }

    /// Sends `Prefer: wait=N` (1–60 s) on task and video creation: the call returns as soon as the
    /// task finishes, or its current state after N seconds.
    pub fn wait(mut self, d: Duration) -> Self {
        self.wait = Some((d.as_secs_f64().round() as u64).clamp(1, 60) as u32);
        self
    }
}

pub(crate) struct Inner {
    pub(crate) api_key: Option<String>,
    pub(crate) base_url: String,
    pub(crate) timeout: Duration,
    pub(crate) max_retries: u32,
    pub(crate) max_retry_delay: Duration,
    pub(crate) headers: Vec<(String, String)>,
    pub(crate) http: reqwest::Client,
    pub(crate) webhook_secrets: Vec<String>,
    /// How long a wait goes on without one good poll (shorter in tests).
    pub(crate) poll_grace: Duration,
}

/// The vber.ai API client. Clone it freely: clones share one connection pool.
#[derive(Clone)]
pub struct Client {
    pub(crate) inner: Arc<Inner>,
}

impl std::fmt::Debug for Client {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("Client")
            .field("base_url", &self.inner.base_url)
            .field("api_key", &self.inner.api_key.as_ref().map(|_| "<set>"))
            .field("timeout", &self.inner.timeout)
            .field("max_retries", &self.inner.max_retries)
            .finish()
    }
}

/// Configures a [`Client`]; unset options come from the environment, then the defaults.
#[derive(Default)]
pub struct ClientBuilder {
    api_key: Option<String>,
    anonymous: bool,
    base_url: Option<String>,
    timeout: Option<Duration>,
    max_retries: Option<u32>,
    max_retry_delay: Option<Duration>,
    headers: Vec<(String, String)>,
    http: Option<reqwest::ClientBuilder>,
    webhook_secrets: Option<Vec<String>>,
}

impl std::fmt::Debug for ClientBuilder {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("ClientBuilder")
            .field("base_url", &self.base_url)
            .field("anonymous", &self.anonymous)
            .finish()
    }
}

impl ClientBuilder {
    /// The API key (default: `VBER_API_KEY`).
    pub fn api_key(mut self, key: impl Into<String>) -> Self {
        self.api_key = Some(key.into().trim().to_string());
        self
    }

    /// Sends no key: only the public catalogue (`models()`) can be called.
    pub fn anonymous(mut self) -> Self {
        self.anonymous = true;
        self
    }

    /// The API origin, with or without `/v1` (default: `VBER_BASE_URL`, then
    /// [`DEFAULT_BASE_URL`]).
    pub fn base_url(mut self, url: impl Into<String>) -> Self {
        self.base_url = Some(url.into());
        self
    }

    /// Bounds one attempt of a buffered call, reading its body included (default 10 minutes). Streams and downloads are not
    /// bounded: drop them to stop.
    pub fn timeout(mut self, d: Duration) -> Self {
        self.timeout = Some(d);
        self
    }

    /// The automatic retries after connection errors, timeouts, `429` and `503` (default 2);
    /// 0 also turns off the wait, up to 10 minutes, for a request answered
    /// `409 request_in_progress`.
    pub fn max_retries(mut self, n: u32) -> Self {
        self.max_retries = Some(n);
        self
    }

    /// The longest `Retry-After` waited out automatically (default 60 s); a longer one is returned
    /// at once as an [`ApiError`] with `retry_after` set.
    pub fn max_retry_delay(mut self, d: Duration) -> Self {
        self.max_retry_delay = Some(d);
        self
    }

    /// Adds a header to every API request (never to result downloads).
    pub fn header(mut self, key: impl Into<String>, value: impl Into<String>) -> Self {
        self.headers.push((key.into(), value.into()));
        self
    }

    /// The underlying HTTP client's settings (proxies, TLS roots, connection pool). The SDK turns
    /// its redirect following off: it follows redirects to result files itself, without the key.
    /// A `read_timeout` also cuts a create that waits for its task (`Prefer: wait`, up to 60 s):
    /// keep it above 75 s, or prefer [`timeout`](Self::timeout).
    pub fn http_client(mut self, builder: reqwest::ClientBuilder) -> Self {
        self.http = Some(builder);
        self
    }

    /// The signing secret of `client.webhooks()` (default: `VBER_WEBHOOK_SECRET`).
    pub fn webhook_secret(mut self, secret: impl Into<String>) -> Self {
        self.webhook_secrets = Some(vec![secret.into()]);
        self
    }

    /// Several signing secrets, during a rotation.
    pub fn webhook_secrets<I: IntoIterator<Item = S>, S: Into<String>>(
        mut self,
        secrets: I,
    ) -> Self {
        self.webhook_secrets = Some(secrets.into_iter().map(Into::into).collect());
        self
    }

    /// Builds the client.
    pub fn build(self) -> Result<Client> {
        let env = |k: &str| {
            std::env::var(k)
                .ok()
                .map(|v| v.trim().to_string())
                .filter(|v| !v.is_empty())
        };
        let api_key = if self.anonymous {
            None
        } else {
            // An explicit key wins over the environment, an empty one included (then: missing).
            let key = match self.api_key {
                Some(k) => Some(k).filter(|k| !k.is_empty()),
                None => env("VBER_API_KEY"),
            };
            Some(key.ok_or_else(|| {
                Error::invalid("missing API key: use ClientBuilder::api_key or set VBER_API_KEY (ClientBuilder::anonymous for catalogue calls)")
            })?)
        };
        let raw = self
            .base_url
            .filter(|u| !u.trim().is_empty())
            .or_else(|| env("VBER_BASE_URL"))
            .unwrap_or_else(|| DEFAULT_BASE_URL.to_string());
        let trimmed = raw.trim().trim_end_matches('/');
        let base_url = trimmed.strip_suffix("/v1").unwrap_or(trimmed).to_string();
        match reqwest::Url::parse(&base_url) {
            Ok(u)
                if matches!(u.scheme(), "http" | "https")
                    && u.host_str().is_some_and(|h| !h.is_empty()) => {}
            _ => return Err(Error::invalid(format!("invalid base URL {base_url}"))),
        }
        let http = self
            .http
            .unwrap_or_default()
            .redirect(reqwest::redirect::Policy::none())
            .build()
            .map_err(|e| Error::invalid(format!("building the HTTP client: {e}")))?;
        let webhook_secrets = self
            .webhook_secrets
            .unwrap_or_else(|| env("VBER_WEBHOOK_SECRET").into_iter().collect());
        Ok(Client {
            inner: Arc::new(Inner {
                api_key,
                base_url,
                timeout: self
                    .timeout
                    .filter(|d| !d.is_zero())
                    .unwrap_or(Duration::from_secs(600)),
                max_retries: self.max_retries.unwrap_or(2),
                max_retry_delay: self.max_retry_delay.unwrap_or(Duration::from_secs(60)),
                headers: self.headers,
                http,
                webhook_secrets,
                poll_grace: Duration::from_secs(300),
            }),
        })
    }
}

impl Client {
    /// A client from the environment (`VBER_API_KEY`, `VBER_BASE_URL`, `VBER_WEBHOOK_SECRET`).
    pub fn new() -> Result<Client> {
        Client::builder().build()
    }

    /// Configures a client.
    pub fn builder() -> ClientBuilder {
        ClientBuilder::default()
    }

    /// The resolved API origin (without `/v1`).
    pub fn base_url(&self) -> &str {
        &self.inner.base_url
    }

    /// The model catalogue.
    pub fn models(&self) -> Models<'_> {
        Models::new(self, RequestOptions::default())
    }

    /// Chat completions.
    pub fn chat(&self) -> Chat<'_> {
        Chat::new(self, RequestOptions::default())
    }

    /// Embeddings.
    pub fn embeddings(&self) -> Embeddings<'_> {
        Embeddings::new(self, RequestOptions::default())
    }

    /// Image generation and editing.
    pub fn images(&self) -> Images<'_> {
        Images::new(self, RequestOptions::default())
    }

    /// Speech and transcription.
    pub fn audio(&self) -> Audio<'_> {
        Audio::new(self, RequestOptions::default())
    }

    /// Asynchronous tasks.
    pub fn tasks(&self) -> Tasks<'_> {
        Tasks::new(self, RequestOptions::default())
    }

    /// OpenAI Videos-compatible videos.
    pub fn videos(&self) -> Videos<'_> {
        Videos::new(self, RequestOptions::default())
    }

    /// Input files.
    pub fn files(&self) -> Files<'_> {
        Files::new(self, RequestOptions::default())
    }

    /// The calling account.
    pub fn account(&self) -> AccountResource<'_> {
        AccountResource::new(self, RequestOptions::default())
    }

    /// Anthropic Messages-compatible messages.
    pub fn messages(&self) -> Messages<'_> {
        Messages::new(self, RequestOptions::default())
    }

    /// OpenAI Responses-compatible responses.
    pub fn responses(&self) -> Responses<'_> {
        Responses::new(self, RequestOptions::default())
    }

    /// The webhook verifier bound to the client's secret(s).
    pub fn webhooks(&self) -> Webhooks<'_> {
        Webhooks {
            secrets: &self.inner.webhook_secrets,
        }
    }
}
