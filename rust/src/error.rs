//! Errors: the API's error table as [`ErrorKind`], transport failures, and the task helpers'
//! outcomes.

use std::fmt;
use std::time::Duration;

use bytes::Bytes;
use reqwest::header::HeaderMap;
use serde::{Deserialize, Serialize};

use crate::outputs::DownloadError;
use crate::types::{File, Money, Task, TaskStatus};

/// Result of every SDK call.
pub type Result<T, E = Error> = std::result::Result<T, E>;

/// The classes of the platform's error table. A class matches itself and the classes above it
/// with [`ErrorKind::is`]: `MaxCostEstimateExceeded` is also `Billing`, `QueueFull` is also `RateLimit`,
/// `ModelRetired` is also `NotFound`, `ContentRejected` is also `Unprocessable`, every 5xx class is also `Server`.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash)]
#[non_exhaustive]
pub enum ErrorKind {
    /// 400 `invalid_request_error`.
    BadRequest,
    /// 401: the key is missing, invalid or revoked.
    Authentication,
    /// 402: balance, spend limit or account restriction.
    Billing,
    /// 402 `max_cost_estimate_exceeded`: the estimate is above the request's `max_cost_estimate`; nothing ran or was
    /// charged.
    MaxCostEstimateExceeded,
    /// 403.
    PermissionDenied,
    /// 404.
    NotFound,
    /// 404 `model_retired`: the model was retired within the last 90 days; `details` says when and
    /// what replaces it. Never retried.
    ModelRetired,
    /// 409 `conflict_error`.
    Conflict,
    /// 409 `task_not_cancellable`: the task has started or finished; never retried.
    TaskNotCancellable,
    /// 422.
    Unprocessable,
    /// 422 `idempotency_key_reused`.
    IdempotencyKeyReused,
    /// 422 `content_rejected`.
    ContentRejected,
    /// 422 `input_unprocessable`.
    InputUnprocessable,
    /// 429.
    RateLimit,
    /// 429 `queue_full`: nothing was created or charged.
    QueueFull,
    /// Every 5xx.
    Server,
    /// 500.
    Internal,
    /// 502.
    GenerationFailed,
    /// 503.
    ServiceUnavailable,
    /// 504.
    GatewayTimeout,
    /// A status and code outside the table.
    Other,
}

impl ErrorKind {
    /// The class above this one, if any.
    pub fn parent(self) -> Option<ErrorKind> {
        use ErrorKind::*;
        match self {
            MaxCostEstimateExceeded => Some(Billing),
            TaskNotCancellable => Some(Conflict),
            QueueFull => Some(RateLimit),
            ModelRetired => Some(NotFound),
            IdempotencyKeyReused | ContentRejected | InputUnprocessable => Some(Unprocessable),
            Internal | GenerationFailed | ServiceUnavailable | GatewayTimeout => Some(Server),
            _ => None,
        }
    }

    /// Whether this class is `class` or below it.
    pub fn is(self, class: ErrorKind) -> bool {
        let mut k = Some(self);
        while let Some(c) = k {
            if c == class {
                return true;
            }
            k = c.parent();
        }
        false
    }

    fn of_code(code: &str) -> Option<ErrorKind> {
        use ErrorKind::*;
        Some(match code {
            "invalid_parameter"
            | "missing_parameter"
            | "unsupported_parameter"
            | "invalid_json" => BadRequest,
            "invalid_api_key" | "revoked_api_key" => Authentication,
            "insufficient_balance" | "spend_limit_exceeded" | "account_restricted" => Billing,
            "max_cost_estimate_exceeded" => MaxCostEstimateExceeded,
            "account_suspended" | "ip_not_allowed" | "scope_not_allowed" => PermissionDenied,
            "model_not_found" | "resource_not_found" => NotFound,
            "model_retired" => ModelRetired,
            "request_in_progress" => Conflict,
            "task_not_cancellable" => TaskNotCancellable,
            "idempotency_key_reused" => IdempotencyKeyReused,
            "content_rejected" => ContentRejected,
            "input_unprocessable" => InputUnprocessable,
            "concurrency_limit_exceeded" | "rate_limit_exceeded" | "rejection_rate_exceeded" => {
                RateLimit
            }
            "queue_full" => QueueFull,
            // Only ever the error code of a task that waited too long in the queue, never an HTTP error.
            "queue_timeout" => RateLimit,
            "internal_error" => Internal,
            "generation_failed" => GenerationFailed,
            "service_unavailable" => ServiceUnavailable,
            "timeout" => GatewayTimeout,
            _ => return None,
        })
    }

    pub(crate) fn of_status(status: u16) -> ErrorKind {
        use ErrorKind::*;
        match status {
            400 => BadRequest,
            401 => Authentication,
            402 => Billing,
            403 => PermissionDenied,
            404 => NotFound,
            409 => Conflict,
            422 => Unprocessable,
            429 => RateLimit,
            500 => Internal,
            502 => GenerationFailed,
            503 => ServiceUnavailable,
            504 => GatewayTimeout,
            _ => Other,
        }
    }
}

/// Accompanies `concurrency_limit_exceeded` and `queue_full` (the refusing pool),
/// `spend_limit_exceeded` (the refusing spend limit) and `model_retired` (when, and what replaces
/// it).
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct ErrorDetails {
    /// The concurrency limit of the pool that refused (the API key's own limit when that refused).
    pub limit: i64,
    /// Slots of that pool in use.
    pub in_use: i64,
    /// Category of the refusing pool; `None` when the API key's own limit refused.
    pub category: Option<String>,
    /// The model whose own pool refused; `None` when the category's pool (or the key's limit) did.
    pub model: Option<String>,
    /// `queue_full`: tasks waiting in that pool.
    pub queued: Option<i64>,
    /// `queue_full`: the most that pool's queue may hold.
    pub queue_limit: Option<i64>,
    /// `spend_limit_exceeded`: which limit refused.
    pub scope: Option<String>,
    /// `spend_limit_exceeded`: the limit's amount.
    pub spend_limit: Option<Money>,
    /// `spend_limit_exceeded`: what is left of it.
    pub remaining: Option<Money>,
    /// `spend_limit_exceeded`: when it resets (Unix seconds).
    pub resets_at: Option<i64>,
    /// `model_retired`: when the model was retired (Unix seconds).
    pub retired_at: Option<i64>,
    /// `model_retired`: the model to use instead; `None` when none is named or it is no longer on
    /// sale.
    pub replacement: Option<String>,
}

/// An error answered by the API, or an error event inside a stream (status 0).
#[derive(Debug, Clone)]
#[non_exhaustive]
pub struct ApiError {
    /// The HTTP status; 0 for an error event inside a stream.
    pub status: u16,
    /// The error type (`invalid_request_error`, …).
    pub error_type: String,
    /// The error code (`invalid_parameter`, …); empty when the body had none.
    pub code: String,
    /// The human-readable message.
    pub message: String,
    /// The request member at fault, when one is.
    pub param: Option<String>,
    /// The request id: quote it in support requests.
    pub request_id: Option<String>,
    /// `Retry-After` (429, 503).
    pub retry_after: Option<Duration>,
    /// Set for `concurrency_limit_exceeded`, `queue_full`, `spend_limit_exceeded` and
    /// `model_retired`.
    pub details: Option<ErrorDetails>,
    /// The task `Tasks::wait` or `Tasks::run` was waiting for; `None` on every other error.
    pub task_id: Option<String>,
    /// The `Idempotency-Key` the failed request was sent under, on every error of a POST: repeat
    /// the same call with it and nothing runs or is charged twice.
    pub idempotency_key: Option<String>,
    /// The response headers.
    pub headers: HeaderMap,
    /// The raw response body.
    pub body: Bytes,
    /// A successful answer that ended early: the request ran.
    pub(crate) unreadable: bool,
    kind: ErrorKind,
}

#[derive(Deserialize)]
struct Envelope {
    error: Option<EnvelopeError>,
    request_id: Option<String>,
}

#[derive(Deserialize)]
struct EnvelopeError {
    #[serde(rename = "type")]
    error_type: Option<String>,
    code: Option<String>,
    message: Option<String>,
    param: Option<String>,
    request_id: Option<String>,
    details: Option<ErrorDetails>,
}

impl ApiError {
    /// Builds the typed error of an error body: the platform envelope or the Anthropic one of
    /// `/v1/messages`. The class follows the code, then the HTTP status (0 for a stream event).
    pub fn from_response(status: u16, body: impl Into<Bytes>, headers: HeaderMap) -> ApiError {
        let body: Bytes = body.into();
        let env: Option<Envelope> = serde_json::from_slice(&body).ok();
        let (err, top_id) = match env {
            Some(e) => (e.error, e.request_id),
            None => (None, None),
        };
        let has_envelope = err.is_some();
        let e = err.unwrap_or(EnvelopeError {
            error_type: None,
            code: None,
            message: None,
            param: None,
            request_id: None,
            details: None,
        });
        let request_id = e
            .request_id
            .filter(|s| !s.is_empty())
            .or(top_id.filter(|s| !s.is_empty()))
            .or_else(|| header(&headers, "x-request-id"));
        let mut message = e.message.unwrap_or_default();
        if message.is_empty() {
            message = if !body.is_empty() && !has_envelope {
                let text = String::from_utf8_lossy(&body[..body.len().min(500)]);
                text.trim().to_string()
            } else if status != 0 {
                format!("HTTP {status}")
            } else {
                "the stream ended with an error event".to_string()
            };
        }
        let code = e.code.unwrap_or_default();
        let kind = ErrorKind::of_code(&code).unwrap_or_else(|| ErrorKind::of_status(status));
        let retry_after = header(&headers, "retry-after").and_then(|v| parse_retry_after(&v));
        ApiError {
            status,
            error_type: e.error_type.unwrap_or_default(),
            code,
            message,
            param: e.param.filter(|s| !s.is_empty()),
            request_id,
            retry_after,
            details: e.details,
            task_id: None,
            idempotency_key: None,
            headers,
            body,
            unreadable: false,
            kind,
        }
    }

    pub(crate) fn local(status: u16, message: impl Into<String>, kind: ErrorKind) -> ApiError {
        ApiError {
            status,
            error_type: String::new(),
            code: String::new(),
            message: message.into(),
            param: None,
            request_id: None,
            retry_after: None,
            details: None,
            task_id: None,
            idempotency_key: None,
            headers: HeaderMap::new(),
            body: Bytes::new(),
            unreadable: false,
            kind,
        }
    }

    /// The most specific class of the error.
    pub fn kind(&self) -> ErrorKind {
        self.kind
    }

    /// The model is not available to the account, or the key's own limit is 0: waiting cannot help.
    pub(crate) fn limit_is_zero(&self) -> bool {
        self.code == "concurrency_limit_exceeded"
            && self.details.as_ref().is_some_and(|d| d.limit == 0)
    }

    /// Whether the error is of `class` or a class below it.
    pub fn is(&self, class: ErrorKind) -> bool {
        self.kind.is(class)
    }
}

impl fmt::Display for ApiError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("vber: ")?;
        if self.status != 0 {
            write!(f, "{} ", self.status)?;
        }
        if !self.code.is_empty() {
            write!(f, "{}: ", self.code)?;
        }
        f.write_str(&self.message)?;
        if let Some(id) = &self.request_id {
            write!(f, " (request {id})")?;
        }
        if self.unreadable || self.code == IN_PROGRESS {
            write_key(f, &self.idempotency_key)?;
        }
        write_task(f, &self.task_id)
    }
}

/// The code of a request whose first attempt, under the same `Idempotency-Key`, is still running.
pub(crate) const IN_PROGRESS: &str = "request_in_progress";

/// Names the key of a request whose result is not known.
fn write_key(f: &mut fmt::Formatter<'_>, key: &Option<String>) -> fmt::Result {
    match key {
        Some(key) => write!(f, " (Idempotency-Key {key})"),
        None => Ok(()),
    }
}

fn write_task(f: &mut fmt::Formatter<'_>, id: &Option<String>) -> fmt::Result {
    match id {
        Some(id) => write!(f, " (task {id})"),
        None => Ok(()),
    }
}

impl std::error::Error for ApiError {}

/// Every error an SDK call can return.
#[derive(Debug)]
#[non_exhaustive]
pub enum Error {
    /// The API answered with an error (or a stream ended with an error event).
    Api(Box<ApiError>),
    /// The request produced no complete response (DNS, TLS, reset, a body cut off) or timed out.
    #[non_exhaustive]
    Connection {
        /// The attempt ran out of time.
        timeout: bool,
        /// The transport error, when there is one.
        source: Option<reqwest::Error>,
        /// The task `Tasks::wait` or `Tasks::run` was waiting for; `None` on every other error.
        task_id: Option<String>,
        /// The `Idempotency-Key` a POST was sent under. It may have run all the same: repeat the
        /// same call with it to get its result without running or paying twice.
        idempotency_key: Option<String>,
    },
    /// `Tasks::wait` / `Tasks::run` gave up before the task was terminal. The task carries on
    /// (running, or waiting in its queue); this is the last state seen. A queued task can still be
    /// canceled free of charge. When no poll was answered at all, only the task's `id` is set.
    WaitTimeout(Box<Task>),
    /// `Tasks::run` ended failed or canceled; any charge is on the task's `cost`. Its error code
    /// is `queue_timeout` for a task that never started (not charged).
    TaskFailed(Box<Task>),
    /// `Tasks::download_all` could not save every file of a task; the others are on disk. Call it again
    /// to fetch only what is missing.
    Download(Box<DownloadError>),
    /// An uploaded file failed validation.
    FileRejected(Box<File>),
    /// A webhook signature is missing, malformed, stale or wrong.
    WebhookVerification(String),
    /// A response was not the JSON its type expects.
    #[non_exhaustive]
    Decode {
        /// The response's request id.
        request_id: Option<String>,
        /// What failed.
        source: serde_json::Error,
        /// The task `Tasks::wait` or `Tasks::run` was waiting for; `None` on every other error.
        task_id: Option<String>,
        /// The `Idempotency-Key` a POST was sent under. The request ran: repeat the same call with
        /// it to get its result without running or paying twice.
        idempotency_key: Option<String>,
    },
    /// Reading or writing a local file.
    Io(std::io::Error),
    /// A configuration or argument the SDK cannot use (missing key, bad URL, empty id, …).
    Invalid(String),
}

impl Error {
    /// The API error, when the API answered with one.
    pub fn api(&self) -> Option<&ApiError> {
        match self {
            Error::Api(e) => Some(e),
            _ => None,
        }
    }

    /// Whether the API answered with an error of `class` (or a class below it).
    pub fn is(&self, class: ErrorKind) -> bool {
        self.api().is_some_and(|e| e.is(class))
    }

    /// Whether the request produced no complete response (timeouts included).
    pub fn is_connection(&self) -> bool {
        matches!(self, Error::Connection { .. })
    }

    /// Whether an attempt ran out of time.
    pub fn is_timeout(&self) -> bool {
        matches!(self, Error::Connection { timeout: true, .. })
    }

    /// The task of a `WaitTimeout` or `TaskFailed` error.
    pub fn task(&self) -> Option<&Task> {
        match self {
            Error::WaitTimeout(t) | Error::TaskFailed(t) => Some(t),
            _ => None,
        }
    }

    /// The task of an error raised by `Tasks::wait`, or by `Tasks::run` once the task existed. The
    /// task carries on after most of them: pick it up with `Tasks::wait` instead of running it again.
    pub fn task_id(&self) -> Option<&str> {
        match self {
            Error::Api(e) => e.task_id.as_deref(),
            Error::Connection { task_id, .. } | Error::Decode { task_id, .. } => task_id.as_deref(),
            Error::WaitTimeout(t) | Error::TaskFailed(t) => Some(&t.id),
            Error::Download(e) => Some(&e.task_id),
            _ => None,
        }
    }

    /// The `Idempotency-Key` a failed POST was sent under. Repeat the same call with it
    /// (`RequestOptions::idempotency_key`) and nothing runs or is charged twice.
    pub fn idempotency_key(&self) -> Option<&str> {
        match self {
            Error::Api(e) => e.idempotency_key.as_deref(),
            Error::Connection {
                idempotency_key, ..
            }
            | Error::Decode {
                idempotency_key, ..
            } => idempotency_key.as_deref(),
            _ => None,
        }
    }

    pub(crate) fn with_task_id(mut self, id: &str) -> Error {
        match &mut self {
            Error::Api(e) => e.task_id = Some(id.into()),
            Error::Connection { task_id, .. } | Error::Decode { task_id, .. } => {
                *task_id = Some(id.into());
            }
            _ => {}
        }
        self
    }

    /// A failed poll that says nothing about the task, so waiting for it goes on.
    pub(crate) fn is_transient(&self) -> bool {
        match self {
            Error::Connection { .. } => true,
            Error::Api(e) => match e.status {
                429 => !e.limit_is_zero(),
                s => s == 408 || s >= 500,
            },
            _ => false,
        }
    }

    pub(crate) fn invalid(message: impl Into<String>) -> Error {
        Error::Invalid(message.into())
    }
}

impl fmt::Display for Error {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Error::Api(e) => e.fmt(f),
            Error::Connection {
                timeout,
                source,
                task_id,
                idempotency_key,
            } => {
                f.write_str(if *timeout {
                    "vber: request timed out"
                } else {
                    "vber: connection error"
                })?;
                if let Some(s) = source {
                    write!(f, ": {s}")?;
                }
                write_key(f, idempotency_key)?;
                write_task(f, task_id)
            }
            Error::WaitTimeout(t) if t.status.as_str().is_empty() => write!(
                f,
                "vber: the status of task {} could not be read before the wait timeout",
                t.id
            ),
            Error::WaitTimeout(t) => {
                let status = t.status.as_str();
                match (t.status == TaskStatus::Queued, t.queue_position) {
                    (true, Some(p)) => write!(
                        f,
                        "vber: task {} is still queued (position {p}) after the wait timeout",
                        t.id
                    ),
                    _ => write!(
                        f,
                        "vber: task {} is still {status} after the wait timeout",
                        t.id
                    ),
                }
            }
            Error::TaskFailed(t) => match &t.error {
                Some(e) => write!(
                    f,
                    "vber: task {} {}: {}: {}",
                    t.id,
                    t.status.as_str(),
                    e.code,
                    e.message
                ),
                None => write!(f, "vber: task {} {}", t.id, t.status.as_str()),
            },
            Error::Download(e) => e.fmt(f),
            Error::FileRejected(file) => {
                write!(f, "vber: file rejected: file {} failed validation", file.id)
            }
            Error::WebhookVerification(m) => write!(f, "vber: webhook verification failed: {m}"),
            Error::Decode {
                source,
                request_id,
                task_id,
                idempotency_key,
            } => {
                f.write_str("vber: invalid JSON in the response")?;
                if let Some(id) = request_id {
                    write!(f, " (request {id})")?;
                }
                write!(f, ": {source}")?;
                write_key(f, idempotency_key)?;
                write_task(f, task_id)
            }
            Error::Io(e) => write!(f, "vber: {e}"),
            Error::Invalid(m) => write!(f, "vber: {m}"),
        }
    }
}

impl std::error::Error for Error {
    fn source(&self) -> Option<&(dyn std::error::Error + 'static)> {
        match self {
            Error::Api(e) => Some(e.as_ref()),
            Error::Connection {
                source: Some(s), ..
            } => Some(s),
            Error::Decode { source, .. } => Some(source),
            Error::Io(e) => Some(e),
            Error::Download(e) => e
                .failed
                .first()
                .map(|(_, e)| e as &(dyn std::error::Error + 'static)),
            _ => None,
        }
    }
}

impl From<ApiError> for Error {
    fn from(e: ApiError) -> Self {
        Error::Api(Box::new(e))
    }
}

impl From<std::io::Error> for Error {
    fn from(e: std::io::Error) -> Self {
        Error::Io(e)
    }
}

pub(crate) fn header(h: &HeaderMap, name: &str) -> Option<String> {
    h.get(name)
        .and_then(|v| v.to_str().ok())
        .map(str::to_string)
        .filter(|s| !s.is_empty())
}

/// `Retry-After` as seconds (fractions accepted) or an HTTP date.
pub(crate) fn parse_retry_after(v: &str) -> Option<Duration> {
    let v = v.trim();
    if let Ok(s) = v.parse::<f64>() {
        return (s.is_finite() && s >= 0.0)
            .then(|| Duration::from_secs_f64(s.min(86_400.0 * 365.0)));
    }
    let at = crate::time::parse_http_date(v)?;
    let now = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .ok()?
        .as_secs() as i64;
    (at > now).then(|| Duration::from_secs((at - now) as u64))
}
