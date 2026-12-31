//! Response models. Every response type carries [`ResponseMeta`] (`.meta()`) and the JSON exactly as
//! the API sent it (`.raw_json()`), so fields this SDK version does not model are never lost.

use std::collections::BTreeMap;

use bytes::Bytes;
use reqwest::header::HeaderMap;
use serde::{Deserialize, Deserializer, Serialize};
use serde_json::{Map, Value};

use crate::error::{Error, Result};
use crate::outputs::OutputFile;

/// A USD amount as a decimal string with exactly 4 places (`"0.2351"`). Never a float: sum
/// amounts with [`crate::to_nano_usd`].
pub type Money = String;

/// A JSON object.
pub type Object = Map<String, Value>;

/// Reads `null` as the type's default (an empty string, list or map).
pub(crate) fn nd<'de, D: Deserializer<'de>, T: Default + Deserialize<'de>>(
    d: D,
) -> Result<T, D::Error> {
    Ok(Option::<T>::deserialize(d)?.unwrap_or_default())
}

/// The abuse-protection budget of the current window (`X-RateLimit-*`).
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct RateLimit {
    /// Requests allowed in the window.
    pub limit: i64,
    /// Requests left in it.
    pub remaining: i64,
    /// Seconds until it resets.
    pub reset: i64,
}

/// What `X-Concurrency-Limit` and `X-Concurrency-Remaining` report on a synchronous generation
/// response.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct ConcurrencySlots {
    /// Limit of the concurrency pool the request counted in.
    pub limit: i64,
    /// How many more requests can start now: the pool's free slots once this request was admitted,
    /// or fewer when the API key's own concurrency limit leaves fewer.
    pub remaining: i64,
}

/// The transport facts of a response.
#[derive(Debug, Clone, Default)]
#[non_exhaustive]
pub struct ResponseMeta {
    /// The HTTP status.
    pub status: u16,
    /// `X-Request-Id`: quote it in support requests.
    pub request_id: Option<String>,
    /// `X-Cost`: the final charge of a billable call, when sent.
    pub cost: Option<Money>,
    /// `None` when the headers are absent.
    pub rate_limit: Option<RateLimit>,
    /// The pool of a synchronous generation response; `None` when the pool is unlimited or the
    /// call is not one. Never set on an error: a refusal by the API key's own limit carries no
    /// `X-Concurrency-*` headers.
    pub concurrency: Option<ConcurrencySlots>,
    /// The `Idempotency-Key` the SDK sent (POST only).
    pub idempotency_key: Option<String>,
    /// Every response header.
    pub headers: HeaderMap,
}

pub(crate) trait SetResponse {
    fn set_response(&mut self, meta: ResponseMeta, raw: Bytes);
}

macro_rules! api_response {
    ($($t:ident),* $(,)?) => {$(
        impl $t {
            /// The response's transport facts (request id, `X-Cost`, rate limit).
            pub fn meta(&self) -> &ResponseMeta {
                &self.meta
            }

            /// The JSON exactly as the API sent it (fields this SDK version does not model included).
            pub fn raw_json(&self) -> &[u8] {
                &self.raw
            }
        }

        impl SetResponse for $t {
            fn set_response(&mut self, meta: ResponseMeta, raw: Bytes) {
                self.meta = meta;
                self.raw = raw;
            }
        }
    )*};
}

api_response!(
    Quote,
    Task,
    TaskList,
    ChatCompletion,
    EmbeddingsResponse,
    ImagesResponse,
    TranscriptionResponse,
    Model,
    ModelDetail,
    ModelList,
    Account,
    File,
    FileList,
    FileDeleted,
    FileUsage,
    Video,
    VideoList,
    VideoDeleted,
    Message,
    Response,
);

/// Returned by every `quote` method (`dry_run`): what would be authorized. Nothing is charged.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct Quote {
    #[serde(deserialize_with = "nd")]
    pub object: String,
    /// A conservative estimate sized from the request, not a cap. The final charge follows the
    /// actual usage (`charge_basis` `"actual_usage"`), is usually lower, and can be higher when the
    /// model used more than estimated, whether or not the call sets `max_cost_estimate`: that limit
    /// checks the estimate only.
    #[serde(deserialize_with = "nd")]
    pub cost_estimate: Money,
    #[serde(deserialize_with = "nd")]
    pub currency: String,
    #[serde(deserialize_with = "nd")]
    pub charge_basis: String,
    /// The request's `max_cost_estimate`; `None` when none was set.
    pub max_cost_estimate: Option<Money>,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

/// The status of a task: `succeeded`, `failed` and `canceled` are terminal.
#[derive(Debug, Clone, PartialEq, Eq, Hash, Serialize, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum TaskStatus {
    /// Waiting for a free slot of its concurrency pool.
    Queued,
    /// Started.
    Processing,
    /// Finished with a result.
    Succeeded,
    /// Finished with an error.
    Failed,
    /// Canceled while queued (never charged).
    Canceled,
    /// A status this SDK version does not know.
    #[serde(untagged)]
    Other(String),
}

impl Default for TaskStatus {
    fn default() -> Self {
        TaskStatus::Other(String::new())
    }
}

impl TaskStatus {
    /// The status as the API spells it.
    pub fn as_str(&self) -> &str {
        match self {
            TaskStatus::Queued => "queued",
            TaskStatus::Processing => "processing",
            TaskStatus::Succeeded => "succeeded",
            TaskStatus::Failed => "failed",
            TaskStatus::Canceled => "canceled",
            TaskStatus::Other(s) => s,
        }
    }

    /// Whether the status is final.
    pub fn is_terminal(&self) -> bool {
        matches!(
            self,
            TaskStatus::Succeeded | TaskStatus::Failed | TaskStatus::Canceled
        )
    }

    /// Whether a task in this status can be canceled: only a queued task (it has not started).
    /// The status can change between a read and a cancel; the cancel's answer is the authority.
    pub fn is_cancellable(&self) -> bool {
        *self == TaskStatus::Queued
    }
}

impl std::fmt::Display for TaskStatus {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(self.as_str())
    }
}

/// Stored on a failed task (the vocabulary of [`crate::ApiError`], without a request id).
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct TaskError {
    #[serde(deserialize_with = "nd")]
    pub r#type: String,
    #[serde(deserialize_with = "nd")]
    pub code: String,
    #[serde(deserialize_with = "nd")]
    pub message: String,
    pub param: Option<String>,
}

/// A unified asynchronous task. `cost` is set once the task is terminal; `cost_estimate`, the
/// conservative estimate it was quoted (not a cap), stays beside it so the two can be compared,
/// and `max_cost_estimate` is the limit on the estimate it was created under (`None` when none was
/// set): `cost` follows the actual usage and can be above it. While queued (waiting for a free concurrency slot), `queue_position` is its place
/// in its pool's queue (1 = next to start); `None` in every other status.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct Task {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub model: String,
    #[serde(deserialize_with = "nd")]
    pub status: TaskStatus,
    pub queue_position: Option<i64>,
    #[serde(deserialize_with = "nd")]
    pub progress: i64,
    pub output: Option<Object>,
    /// The result files are gone (retention ended at `expires_at`, or they were deleted); `output`
    /// then carries no URLs.
    #[serde(deserialize_with = "nd")]
    pub output_expired: bool,
    pub error: Option<TaskError>,
    pub cost: Option<Money>,
    pub cost_estimate: Option<Money>,
    pub max_cost_estimate: Option<Money>,
    #[serde(deserialize_with = "nd")]
    pub currency: String,
    pub usage: Option<Value>,
    #[serde(deserialize_with = "nd")]
    pub created_at: i64,
    /// When it began waiting in the queue; `None` when it started as soon as it was created.
    pub queued_at: Option<i64>,
    /// When it left the queue and started; `None` while queued and if it never started.
    pub started_at: Option<i64>,
    pub completed_at: Option<i64>,
    #[serde(deserialize_with = "nd")]
    pub expires_at: i64,
    #[serde(deserialize_with = "nd")]
    pub metadata: BTreeMap<String, String>,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

impl Task {
    /// A task value of your own (for example a stored one), to pass to `Tasks::download`.
    pub fn new(id: impl Into<String>, status: TaskStatus) -> Task {
        Task {
            id: id.into(),
            status,
            ..Task::default()
        }
    }

    /// Every result file of the task output, each once, with what it is and the `filename` to save it
    /// under: the main artefact first. The links stop working at `expires_at` at the latest; for an
    /// account whose links are signed, reading the task again gives fresh ones.
    pub fn output_files(&self) -> Vec<OutputFile> {
        self.output
            .as_ref()
            .map(crate::outputs::output_files)
            .unwrap_or_default()
    }

    /// The URL of every file of [`output_files`](Self::output_files), in the same order.
    pub fn output_urls(&self) -> Vec<String> {
        self.output_files().into_iter().map(|f| f.url).collect()
    }
}

/// One page of tasks.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct TaskList {
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub data: Vec<Task>,
    pub next_cursor: Option<String>,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

// ---- chat ----

/// One message of a chat request. `content` is a string or a list of content parts.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChatMessage {
    #[serde(deserialize_with = "nd")]
    pub role: String,
    pub content: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub name: Option<String>,
    #[serde(skip_serializing_if = "Vec::is_empty", deserialize_with = "nd")]
    pub tool_calls: Vec<ChatToolCall>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tool_call_id: Option<String>,
}

impl ChatMessage {
    /// A message of `role` with text or content parts.
    pub fn new(role: impl Into<String>, content: impl Into<Value>) -> ChatMessage {
        ChatMessage {
            role: role.into(),
            content: Some(content.into()),
            ..ChatMessage::default()
        }
    }

    /// A `user` message.
    pub fn user(content: impl Into<Value>) -> ChatMessage {
        ChatMessage::new("user", content)
    }

    /// A `system` message.
    pub fn system(content: impl Into<Value>) -> ChatMessage {
        ChatMessage::new("system", content)
    }

    /// An `assistant` message.
    pub fn assistant(content: impl Into<Value>) -> ChatMessage {
        ChatMessage::new("assistant", content)
    }

    /// A `tool` message answering the call `tool_call_id`.
    pub fn tool(tool_call_id: impl Into<String>, content: impl Into<Value>) -> ChatMessage {
        ChatMessage {
            tool_call_id: Some(tool_call_id.into()),
            ..ChatMessage::new("tool", content)
        }
    }
}

/// Sends an assistant reply back as it came (with its tool calls) on the next turn of a tool round
/// trip: `messages.push(reply.choices[0].message.clone().into())`.
impl From<ChatCompletionMessage> for ChatMessage {
    fn from(m: ChatCompletionMessage) -> ChatMessage {
        ChatMessage {
            role: if m.role.is_empty() {
                "assistant".to_string()
            } else {
                m.role
            },
            content: m.content.map(Value::String),
            tool_calls: m.tool_calls,
            ..ChatMessage::default()
        }
    }
}

/// A function call requested by the model.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChatToolCall {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub r#type: String,
    pub function: ChatToolFunction,
}

/// The function of a tool call; `arguments` is JSON text.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChatToolFunction {
    #[serde(deserialize_with = "nd")]
    pub name: String,
    #[serde(deserialize_with = "nd")]
    pub arguments: String,
}

/// The token counts and the final charge of a chat completion.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChatUsage {
    #[serde(deserialize_with = "nd")]
    pub prompt_tokens: i64,
    #[serde(deserialize_with = "nd")]
    pub completion_tokens: i64,
    #[serde(deserialize_with = "nd")]
    pub total_tokens: i64,
    #[serde(deserialize_with = "nd")]
    pub cost: Money,
    #[serde(deserialize_with = "nd")]
    pub currency: String,
    pub prompt_tokens_details: Option<PromptTokensDetails>,
    pub completion_tokens_details: Option<CompletionTokensDetails>,
}

/// Cached and audio prompt tokens.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct PromptTokensDetails {
    pub cached_tokens: Option<i64>,
    pub cache_write_tokens: Option<i64>,
    pub audio_tokens: Option<i64>,
    /// In neither `cached_tokens` nor `audio_tokens`.
    pub cached_audio_tokens: Option<i64>,
}

/// Reasoning and audio tokens.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct CompletionTokensDetails {
    pub reasoning_tokens: Option<i64>,
    pub audio_tokens: Option<i64>,
}

/// The assistant message of a choice.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChatCompletionMessage {
    #[serde(deserialize_with = "nd")]
    pub role: String,
    pub content: Option<String>,
    pub reasoning_content: Option<String>,
    pub refusal: Option<String>,
    #[serde(deserialize_with = "nd")]
    pub tool_calls: Vec<ChatToolCall>,
}

impl ChatCompletionMessage {
    /// The content, or `""` when the message only carries tool calls.
    pub fn text(&self) -> &str {
        self.content.as_deref().unwrap_or("")
    }
}

/// One choice of a completion.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChatCompletionChoice {
    #[serde(deserialize_with = "nd")]
    pub index: i64,
    pub message: ChatCompletionMessage,
    #[serde(deserialize_with = "nd")]
    pub finish_reason: String,
}

/// A synchronous chat completion.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChatCompletion {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub created: i64,
    #[serde(deserialize_with = "nd")]
    pub model: String,
    #[serde(deserialize_with = "nd")]
    pub choices: Vec<ChatCompletionChoice>,
    pub usage: ChatUsage,
    pub system_fingerprint: Option<String>,
    #[serde(skip)]
    pub(crate) meta: ResponseMeta,
    #[serde(skip)]
    pub(crate) raw: Bytes,
}

/// One SSE payload of a streamed completion.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChatCompletionChunk {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub created: i64,
    #[serde(deserialize_with = "nd")]
    pub model: String,
    #[serde(deserialize_with = "nd")]
    pub choices: Vec<ChunkChoice>,
    /// Set on the final chunk only.
    pub usage: Option<ChatUsage>,
}

/// One choice of a chunk.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChunkChoice {
    #[serde(deserialize_with = "nd")]
    pub index: i64,
    pub delta: ChunkDelta,
    pub finish_reason: Option<String>,
}

/// What a chunk adds to its choice.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChunkDelta {
    pub role: Option<String>,
    pub content: Option<String>,
    pub reasoning_content: Option<String>,
    pub refusal: Option<String>,
    #[serde(deserialize_with = "nd")]
    pub tool_calls: Vec<ChunkToolCall>,
}

/// A piece of a tool call; pieces with the same `index` join into one call.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChunkToolCall {
    #[serde(deserialize_with = "nd")]
    pub index: i64,
    pub id: Option<String>,
    pub r#type: Option<String>,
    pub function: Option<ChunkFunction>,
}

/// A piece of a tool call's function.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ChunkFunction {
    pub name: Option<String>,
    pub arguments: Option<String>,
}

// ---- embeddings, images, audio ----

/// The vectors and the charge of an embeddings request.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct EmbeddingsResponse {
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub data: Vec<Embedding>,
    #[serde(deserialize_with = "nd")]
    pub model: String,
    pub usage: EmbeddingsUsage,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

impl EmbeddingsResponse {
    /// `data[i].embedding` of a float response.
    pub fn vector(&self, i: usize) -> Result<Vec<f64>> {
        let e = self
            .data
            .get(i)
            .ok_or_else(|| Error::invalid(format!("no embedding at index {i}")))?;
        serde_json::from_value(e.embedding.clone()).map_err(|source| Error::Decode {
            request_id: self.meta.request_id.clone(),
            source,
            task_id: None,
            idempotency_key: None,
        })
    }
}

/// One embedding: a list of floats (`encoding_format` `float`) or a base64 string.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct Embedding {
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub index: i64,
    pub embedding: Value,
}

/// The token counts and charge of an embeddings request.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct EmbeddingsUsage {
    #[serde(deserialize_with = "nd")]
    pub prompt_tokens: i64,
    #[serde(deserialize_with = "nd")]
    pub total_tokens: i64,
    #[serde(deserialize_with = "nd")]
    pub cost: Money,
    #[serde(deserialize_with = "nd")]
    pub currency: String,
}

/// The OpenAI image shape plus the charge.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ImagesResponse {
    #[serde(deserialize_with = "nd")]
    pub created: i64,
    #[serde(deserialize_with = "nd")]
    pub data: Vec<ImageData>,
    pub usage: Option<Value>,
    #[serde(deserialize_with = "nd")]
    pub cost: Money,
    #[serde(deserialize_with = "nd")]
    pub currency: String,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

/// One generated image: a URL, or base64 bytes (`response_format` `b64_json`).
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ImageData {
    pub url: Option<String>,
    pub b64_json: Option<String>,
    pub revised_prompt: Option<String>,
    /// What the image is when a request returns more than its result (`base` and `layer` for an
    /// image split into layers); `None` for the result itself.
    pub role: Option<String>,
    /// Place in the stack, `0` at the bottom.
    pub index: Option<i64>,
    pub name: Option<String>,
    pub description: Option<String>,
    /// Where the image sits on the base image, in pixels: `[left, top, right, bottom]`.
    pub r#box: Option<Vec<i64>>,
    pub width: Option<i64>,
    pub height: Option<i64>,
}

/// A JSON transcription.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct TranscriptionResponse {
    #[serde(deserialize_with = "nd")]
    pub text: String,
    pub language: Option<String>,
    pub duration: Option<f64>,
    #[serde(deserialize_with = "nd")]
    pub segments: Vec<TranscriptionSegment>,
    pub usage: Option<Value>,
    #[serde(deserialize_with = "nd")]
    pub cost: Money,
    #[serde(deserialize_with = "nd")]
    pub currency: String,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

/// A timed segment of a `verbose_json` transcription.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct TranscriptionSegment {
    #[serde(deserialize_with = "nd")]
    pub id: i64,
    #[serde(deserialize_with = "nd")]
    pub start: f64,
    #[serde(deserialize_with = "nd")]
    pub end: f64,
    #[serde(deserialize_with = "nd")]
    pub text: String,
}

// ---- models ----

/// One price line; `price` is an exact decimal string (4 to 9 places).
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct PriceItem {
    #[serde(deserialize_with = "nd")]
    pub meter: String,
    #[serde(deserialize_with = "nd")]
    pub per: i64,
    #[serde(deserialize_with = "nd")]
    pub price: String,
    pub conditions: Option<Object>,
    pub label: Option<String>,
    /// Restates the price in a unit people know, for display only (a token-billed video model:
    /// the price of one second). The charge is always the meter quantity × `price`. `None` on most
    /// lines.
    pub reference: Option<PriceReference>,
    /// The started unit the line is charged in: the quantity is rounded up to a multiple of it
    /// before `price` applies (`"1"`: every started second). `None`: the exact quantity.
    pub increment: Option<String>,
    /// How many units of the line every request gets without charge (`1`: the first input image is
    /// free). `None`: every unit is charged.
    pub included: Option<i64>,
}

/// A price restated per one unit of another meter; `price` is an exact decimal string and
/// approximate.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct PriceReference {
    #[serde(deserialize_with = "nd")]
    pub meter: String,
    #[serde(deserialize_with = "nd")]
    pub price: String,
}

/// A model's prices (the calling account's prices when authenticated).
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ModelPricing {
    #[serde(deserialize_with = "nd")]
    pub currency: String,
    #[serde(deserialize_with = "nd")]
    pub r#type: String,
    pub starting_price: Option<PriceItem>,
    #[serde(deserialize_with = "nd")]
    pub items: Vec<PriceItem>,
    pub min_charge: Option<Money>,
}

/// A catalogue entry.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct Model {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub display_name: String,
    pub vendor: Option<String>,
    #[serde(deserialize_with = "nd")]
    pub modality: String,
    #[serde(deserialize_with = "nd")]
    pub task_types: Vec<String>,
    #[serde(deserialize_with = "nd")]
    pub mode: String,
    #[serde(deserialize_with = "nd")]
    pub endpoint: String,
    #[serde(deserialize_with = "nd")]
    pub status: String,
    /// Unix time (seconds) a `deprecated` model stops working: from then on it leaves the list and
    /// calls to it fail with `model_retired` (for 90 days, then `model_not_found`). `None` when
    /// no end time is set.
    pub retires_at: Option<i64>,
    /// ID of the model to move to; `None` when none is named.
    pub replacement: Option<String>,
    #[serde(deserialize_with = "nd")]
    pub tags: Vec<String>,
    #[serde(deserialize_with = "nd")]
    pub description: String,
    pub pricing: ModelPricing,
    #[serde(deserialize_with = "nd")]
    pub created_at: i64,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

/// A ready-to-send input of a model.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ModelExample {
    #[serde(deserialize_with = "nd")]
    pub title: String,
    #[serde(deserialize_with = "nd")]
    pub input: Object,
    pub output_preview: Option<Object>,
}

/// A model with its JSON Schemas and examples. It dereferences to its [`Model`].
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ModelDetail {
    #[serde(flatten)]
    pub model: Model,
    /// The kinds of file a chat model reads in its messages beside text: `image`, `audio`, `video`,
    /// `document`. Empty: text only, or not a chat model.
    #[serde(deserialize_with = "nd")]
    pub chat_inputs: Vec<String>,
    #[serde(deserialize_with = "nd")]
    pub input_schema: Object,
    #[serde(deserialize_with = "nd")]
    pub output_schema: Object,
    #[serde(deserialize_with = "nd")]
    pub examples: Vec<ModelExample>,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

impl std::ops::Deref for ModelDetail {
    type Target = Model;
    fn deref(&self) -> &Model {
        &self.model
    }
}

/// The catalogue.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ModelList {
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub data: Vec<Model>,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

// ---- account ----

/// The next tier of a pool's concurrency limit.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ConcurrencyNextTier {
    #[serde(deserialize_with = "nd")]
    pub min_spend: Money,
    #[serde(deserialize_with = "nd")]
    pub concurrency: i64,
    /// The additional 28-day spend needed to reach it.
    #[serde(deserialize_with = "nd")]
    pub remaining: Money,
}

/// One concurrency pool of the account: a category's shared pool (`model` `None`) or a model's own
/// pool. `limit` `None` means unlimited, `Some(0)` that the pool's models are not available.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ConcurrencyPool {
    /// Set on a model's own pool.
    pub model: Option<String>,
    #[serde(deserialize_with = "nd")]
    pub category: String,
    pub limit: Option<i64>,
    /// Synchronous requests in progress plus started, unfinished tasks.
    #[serde(deserialize_with = "nd")]
    pub in_use: i64,
    /// Tasks waiting for a free slot.
    #[serde(deserialize_with = "nd")]
    pub queued: i64,
    /// `None` when the limit does not depend on spend or is at its top tier.
    pub next_tier: Option<ConcurrencyNextTier>,
    /// The limit once the pending downgrade (`downgrade_at`) takes effect.
    pub downgrade_to: Option<i64>,
}

/// Every pool. A request to a model counts in the model's own pool when it is listed in `models`,
/// otherwise in its category's pool.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct AccountConcurrency {
    #[serde(deserialize_with = "nd")]
    pub spend_28d: Money,
    #[serde(deserialize_with = "nd")]
    pub window_days: i64,
    /// When a pending tier downgrade takes effect (Unix seconds); `None` when none.
    pub downgrade_at: Option<i64>,
    #[serde(deserialize_with = "nd")]
    pub categories: Vec<ConcurrencyPool>,
    #[serde(deserialize_with = "nd")]
    pub models: Vec<ConcurrencyPool>,
}

/// The account's monthly spend limit.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct AccountLimits {
    pub monthly_spend_limit: Option<Money>,
    #[serde(deserialize_with = "nd")]
    pub month_spend: Money,
}

/// The calling API key and its limits.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct AccountKey {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub name: String,
    #[serde(deserialize_with = "nd")]
    pub kind: String,
    #[serde(deserialize_with = "nd")]
    pub scopes: Vec<String>,
    pub daily_limit: Option<Money>,
    pub monthly_limit: Option<Money>,
    #[serde(deserialize_with = "nd")]
    pub day_spend: Money,
    #[serde(deserialize_with = "nd")]
    pub month_spend: Money,
    pub concurrency_limit: Option<i64>,
}

/// The balance, the concurrency pools and the limits of the calling key.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct Account {
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub status: String,
    #[serde(deserialize_with = "nd")]
    pub balance: Money,
    #[serde(deserialize_with = "nd")]
    pub available: Money,
    #[serde(deserialize_with = "nd")]
    pub currency: String,
    pub concurrency: AccountConcurrency,
    pub limits: AccountLimits,
    pub key: AccountKey,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

// ---- files ----

/// The direct-upload instructions of a new file.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct FileUpload {
    #[serde(deserialize_with = "nd")]
    pub url: String,
    #[serde(deserialize_with = "nd")]
    pub method: String,
    #[serde(deserialize_with = "nd")]
    pub headers: BTreeMap<String, String>,
    #[serde(deserialize_with = "nd")]
    pub expires_at: i64,
}

/// What was measured from a file's content when it became `ready`; members that do not apply to
/// the media type are `None`.
#[derive(Debug, Clone, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct FileMedia {
    pub width: Option<i64>,
    pub height: Option<i64>,
    pub duration_seconds: Option<f64>,
    pub fps: Option<f64>,
}

/// A file: a one-off input, or a file of the asset library (`purpose` `"library"`). Its `url` and
/// its `id` are accepted by any URL input parameter once `status` is `ready`.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct File {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub filename: String,
    #[serde(deserialize_with = "nd")]
    pub content_type: String,
    #[serde(deserialize_with = "nd")]
    pub size: i64,
    #[serde(deserialize_with = "nd")]
    pub status: String,
    pub url: Option<String>,
    #[serde(deserialize_with = "nd")]
    pub created_at: i64,
    /// Unix time (seconds) the file is deleted; `None` for a library file, which is kept until it
    /// is deleted.
    pub expires_at: Option<i64>,
    /// `"input"` or `"library"`.
    pub purpose: Option<String>,
    /// Library files only: the folder path; `""` is the top level.
    pub folder: Option<String>,
    /// Library files only.
    #[serde(deserialize_with = "nd")]
    pub tags: Vec<String>,
    /// Library files only: the hex SHA-256 of the content.
    pub sha256: Option<String>,
    pub media: Option<FileMedia>,
    /// Only in the answer of `create`, and `None` there when the library already holds the same
    /// content.
    pub upload: Option<FileUpload>,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

/// One page of the asset library.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct FileList {
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub data: Vec<File>,
    pub next_cursor: Option<String>,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

/// Confirms the deletion of a file.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct FileDeleted {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub deleted: bool,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

/// What one folder of the asset library holds directly.
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct FileUsageFolder {
    /// The folder path; `""` is the top level.
    #[serde(deserialize_with = "nd")]
    pub path: String,
    #[serde(deserialize_with = "nd")]
    pub files: i64,
    #[serde(deserialize_with = "nd")]
    pub bytes: i64,
}

/// What the asset library holds against what it may hold, and whether the account has opened its
/// library: files can be added only to an open one (`files().enable()`).
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct FileUsage {
    #[serde(deserialize_with = "nd")]
    pub object: String,
    /// The total size of the library, uploads that are still pending included.
    #[serde(deserialize_with = "nd")]
    pub bytes_used: i64,
    /// What the library may hold.
    #[serde(deserialize_with = "nd")]
    pub bytes_limit: i64,
    #[serde(deserialize_with = "nd")]
    pub files: i64,
    /// Whether the account has opened its asset library.
    #[serde(deserialize_with = "nd")]
    pub enabled: bool,
    /// When the library was opened (Unix seconds); `None` while it is not open.
    pub enabled_at: Option<i64>,
    /// The total the account must have paid before it can open its library; `"0.0000"` means
    /// there is no condition.
    #[serde(deserialize_with = "nd")]
    pub min_paid: Money,
    /// What the account has paid so far.
    #[serde(deserialize_with = "nd")]
    pub paid: Money,
    /// Whether `paid` has reached `min_paid`; an open library takes no new files while it has
    /// not.
    #[serde(deserialize_with = "nd")]
    pub eligible: bool,
    /// Every folder that holds a file.
    #[serde(deserialize_with = "nd")]
    pub folders: Vec<FileUsageFolder>,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

// ---- videos (OpenAI Videos-compatible) ----

/// A task of a video model in the OpenAI Videos shape.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct Video {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub model: String,
    #[serde(deserialize_with = "nd")]
    pub status: String,
    #[serde(deserialize_with = "nd")]
    pub progress: i64,
    #[serde(deserialize_with = "nd")]
    pub created_at: i64,
    pub completed_at: Option<i64>,
    #[serde(deserialize_with = "nd")]
    pub expires_at: i64,
    pub prompt: Option<String>,
    pub seconds: Option<String>,
    pub size: Option<String>,
    pub error: Option<TaskError>,
    pub cost: Option<Money>,
    pub cost_estimate: Option<Money>,
    #[serde(deserialize_with = "nd")]
    pub currency: String,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

/// One page of videos.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct VideoList {
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub data: Vec<Video>,
    pub first_id: Option<String>,
    pub last_id: Option<String>,
    #[serde(deserialize_with = "nd")]
    pub has_more: bool,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

/// Confirms a deletion.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct VideoDeleted {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub deleted: bool,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

// ---- compatibility surfaces ----

/// An Anthropic Messages-compatible response.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct Message {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub r#type: String,
    #[serde(deserialize_with = "nd")]
    pub role: String,
    #[serde(deserialize_with = "nd")]
    pub model: String,
    #[serde(deserialize_with = "nd")]
    pub content: Vec<Object>,
    pub stop_reason: Option<String>,
    pub stop_sequence: Option<String>,
    pub usage: MessageUsage,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

impl Message {
    /// The text blocks, joined.
    pub fn text(&self) -> String {
        self.content
            .iter()
            .filter(|b| b.get("type").and_then(Value::as_str) == Some("text"))
            .filter_map(|b| b.get("text").and_then(Value::as_str))
            .collect()
    }
}

/// The token counts and charge of a message.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct MessageUsage {
    #[serde(deserialize_with = "nd")]
    pub input_tokens: i64,
    #[serde(deserialize_with = "nd")]
    pub output_tokens: i64,
    pub cache_creation_input_tokens: Option<i64>,
    pub cache_read_input_tokens: Option<i64>,
    pub cost: Option<Money>,
    pub currency: Option<String>,
}

/// An OpenAI Responses-compatible response.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct Response {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub created_at: i64,
    #[serde(deserialize_with = "nd")]
    pub status: String,
    #[serde(deserialize_with = "nd")]
    pub model: String,
    #[serde(deserialize_with = "nd")]
    pub output: Vec<Object>,
    pub error: Option<Value>,
    pub usage: Option<ResponseUsage>,
    #[serde(skip)]
    meta: ResponseMeta,
    #[serde(skip)]
    raw: Bytes,
}

impl Response {
    /// The `output_text` parts of the message items, joined.
    pub fn output_text(&self) -> String {
        let mut s = String::new();
        for item in self
            .output
            .iter()
            .filter(|i| i.get("type").and_then(Value::as_str) == Some("message"))
        {
            for part in item
                .get("content")
                .and_then(Value::as_array)
                .into_iter()
                .flatten()
            {
                if part.get("type").and_then(Value::as_str) == Some("output_text") {
                    s.push_str(part.get("text").and_then(Value::as_str).unwrap_or(""));
                }
            }
        }
        s
    }
}

/// The token counts and charge of a response.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct ResponseUsage {
    #[serde(deserialize_with = "nd")]
    pub input_tokens: i64,
    #[serde(deserialize_with = "nd")]
    pub output_tokens: i64,
    #[serde(deserialize_with = "nd")]
    pub total_tokens: i64,
    pub cost: Option<Money>,
    pub currency: Option<String>,
}

/// One event of a Messages or Responses stream: its `type` and the whole event.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[non_exhaustive]
pub struct StreamEvent {
    /// The event type (`message_start`, `response.output_text.delta`, …).
    pub r#type: String,
    /// The whole event.
    pub data: Value,
}

impl StreamEvent {
    pub(crate) fn from_json(raw: &str) -> serde_json::Result<StreamEvent> {
        let data: Value = serde_json::from_str(raw)?;
        let r#type = data
            .get("type")
            .and_then(Value::as_str)
            .unwrap_or("")
            .to_string();
        Ok(StreamEvent { r#type, data })
    }

    /// Decodes the event into the shape of its type.
    pub fn decode<T: serde::de::DeserializeOwned>(&self) -> serde_json::Result<T> {
        T::deserialize(&self.data)
    }
}

// ---- webhooks ----

/// A verified webhook delivery. `data` is the full payload of the event type.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct WebhookEvent {
    #[serde(deserialize_with = "nd")]
    pub id: String,
    #[serde(deserialize_with = "nd")]
    pub object: String,
    #[serde(deserialize_with = "nd")]
    pub r#type: String,
    #[serde(deserialize_with = "nd")]
    pub created_at: i64,
    pub data: Value,
}

impl WebhookEvent {
    /// The task snapshot of a `task.*` event.
    pub fn task(&self) -> Result<Task> {
        serde_json::from_value(self.data.clone()).map_err(|source| Error::Decode {
            request_id: None,
            source,
            task_id: None,
            idempotency_key: None,
        })
    }

    /// The payload of a `balance.low` event.
    pub fn balance_low(&self) -> Result<BalanceLow> {
        serde_json::from_value(self.data.clone()).map_err(|source| Error::Decode {
            request_id: None,
            source,
            task_id: None,
            idempotency_key: None,
        })
    }
}

/// The payload of a `balance.low` event.
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
#[serde(default)]
#[non_exhaustive]
pub struct BalanceLow {
    #[serde(deserialize_with = "nd")]
    pub available: Money,
    #[serde(deserialize_with = "nd")]
    pub balance: Money,
    #[serde(deserialize_with = "nd")]
    pub threshold: Money,
    #[serde(deserialize_with = "nd")]
    pub currency: String,
}
