//! Request bodies. Build them with struct literals and `..Default::default()`:
//!
//! ```
//! use vber::{ChatCompletionParams, ChatMessage};
//!
//! let params = ChatCompletionParams {
//!     model: "<chat-model-id>".into(),
//!     messages: vec![ChatMessage::user("Hello")],
//!     max_cost_estimate: Some("0.5000".into()),
//!     ..Default::default()
//! };
//! ```
//!
//! `extra` carries further top-level body members (model parameters of the model's
//! `input_schema`); a named field wins on a clash. Every billable request takes `max_cost_estimate` (USD,
//! e.g. `"0.5000"`): a larger conservative estimate fails with
//! [`ErrorKind::MaxCostEstimateExceeded`](crate::ErrorKind::MaxCostEstimateExceeded) before any work.
//! It checks the estimate only: the charge follows actual usage and can be above it.

use std::collections::BTreeMap;

use bytes::Bytes;
use serde::Serialize;
use serde_json::Value;

use crate::types::{ChatMessage, Money, Object, TaskStatus};

/// Further top-level body members, merged into the JSON body (or the multipart form).
pub type Extra = Object;

pub(crate) trait Params: Serialize {
    fn extra(&self) -> &Extra;
}

/// The JSON body of `params` with its `extra` members merged in (named fields win).
pub(crate) fn body_of<P: Params>(params: &P) -> serde_json::Result<Object> {
    let mut m = match serde_json::to_value(params)? {
        Value::Object(m) => m,
        _ => Object::new(),
    };
    for (k, v) in params.extra() {
        m.entry(k.clone()).or_insert_with(|| v.clone());
    }
    Ok(m)
}

macro_rules! params {
    ($($t:ident),* $(,)?) => {$(
        impl Params for $t {
            fn extra(&self) -> &Extra {
                &self.extra
            }
        }
    )*};
}

params!(
    ChatCompletionParams,
    EmbeddingParams,
    ImageGenerateParams,
    SpeechParams,
    TaskCreateParams,
    VideoCreateParams,
    MessageParams,
    ResponseParams
);

/// The body of a chat completion.
#[derive(Debug, Clone, Default, Serialize)]
pub struct ChatCompletionParams {
    pub model: String,
    pub messages: Vec<ChatMessage>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_tokens: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_completion_tokens: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub temperature: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub top_p: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub presence_penalty: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub frequency_penalty: Option<f64>,
    /// A string or a list of strings.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub stop: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub seed: Option<i64>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub tools: Vec<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tool_choice: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub parallel_tool_calls: Option<bool>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub response_format: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub reasoning_effort: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub user: Option<String>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_cost_estimate: Option<Money>,
    /// Further body members.
    #[serde(skip)]
    pub extra: Extra,
}

/// The body of an embeddings request. `input` is a string or a list of strings.
#[derive(Debug, Clone, Default, Serialize)]
pub struct EmbeddingParams {
    pub model: String,
    pub input: Value,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub encoding_format: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub dimensions: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub user: Option<String>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_cost_estimate: Option<Money>,
    /// Further body members.
    #[serde(skip)]
    pub extra: Extra,
}

/// The body of an image generation.
#[derive(Debug, Clone, Default, Serialize)]
pub struct ImageGenerateParams {
    pub model: String,
    pub prompt: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub n: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub size: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub response_format: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub user: Option<String>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_cost_estimate: Option<Money>,
    /// Further body members.
    #[serde(skip)]
    pub extra: Extra,
}

/// Binary input sent as a multipart part.
#[derive(Debug, Clone, Default)]
pub struct FileData {
    /// The part's filename (default `<field>-<n>`).
    pub filename: Option<String>,
    /// The part's content type (default `application/octet-stream`).
    pub content_type: Option<String>,
    /// The bytes.
    pub data: Bytes,
}

impl FileData {
    /// Bytes with a filename and a content type.
    pub fn new(
        filename: impl Into<String>,
        content_type: impl Into<String>,
        data: impl Into<Bytes>,
    ) -> FileData {
        FileData {
            filename: Some(filename.into()),
            content_type: Some(content_type.into()),
            data: data.into(),
        }
    }

    /// Reads a local file; the content type is left to the server's sniffing unless you set it.
    pub async fn from_path(path: impl AsRef<std::path::Path>) -> std::io::Result<FileData> {
        let path = path.as_ref();
        let data = tokio::fs::read(path).await?;
        let filename = path.file_name().map(|n| n.to_string_lossy().into_owned());
        Ok(FileData {
            filename,
            content_type: None,
            data: data.into(),
        })
    }
}

/// An image edit: `image` / `mask` as URLs (HTTPS, `data:` or a file URL) are sent as JSON;
/// `image_files` / `mask_file` as multipart.
#[derive(Debug, Clone, Default)]
pub struct ImageEditParams {
    pub model: String,
    pub prompt: String,
    pub image: Vec<String>,
    pub image_files: Vec<FileData>,
    pub mask: Option<String>,
    pub mask_file: Option<FileData>,
    pub n: Option<i64>,
    pub size: Option<String>,
    pub response_format: Option<String>,
    pub user: Option<String>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    pub max_cost_estimate: Option<Money>,
    /// Further body members.
    pub extra: Extra,
}

/// The body of a speech synthesis.
#[derive(Debug, Clone, Default, Serialize)]
pub struct SpeechParams {
    pub model: String,
    pub input: String,
    pub voice: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub response_format: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub speed: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub user: Option<String>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_cost_estimate: Option<Money>,
    /// Further body members.
    #[serde(skip)]
    pub extra: Extra,
}

/// A multipart transcription request.
#[derive(Debug, Clone, Default)]
pub struct TranscriptionParams {
    pub file: FileData,
    pub model: String,
    pub language: Option<String>,
    pub prompt: Option<String>,
    /// `json` (default) or `verbose_json` for `create`; `text`, `srt` or `vtt` for `create_text`.
    pub response_format: Option<String>,
    pub temperature: Option<f64>,
    pub user: Option<String>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    pub max_cost_estimate: Option<Money>,
    /// Further form fields.
    pub extra: Extra,
}

/// The body of `POST /v1/tasks`. `input` is validated against the model's `input_schema`.
#[derive(Debug, Clone, Default, Serialize)]
pub struct TaskCreateParams {
    pub model: String,
    /// The model's input, an object matching its `input_schema`: `json!({"prompt": …})`.
    pub input: Value,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub webhook_url: Option<String>,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    pub metadata: BTreeMap<String, String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub user: Option<String>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_cost_estimate: Option<Money>,
    /// Further body members.
    #[serde(skip)]
    pub extra: Extra,
}

/// Filters of `GET /v1/tasks`.
#[derive(Debug, Clone, Default)]
pub struct TaskListParams {
    /// Page size.
    pub limit: Option<u32>,
    /// The `next_cursor` of the previous page.
    pub cursor: Option<String>,
    pub status: Option<TaskStatus>,
    pub model: Option<String>,
    /// Unix seconds.
    pub created_after: Option<i64>,
    /// Unix seconds.
    pub created_before: Option<i64>,
}

/// The OpenAI Videos request. `input_reference` is a URL string or a reference object
/// (`{"file_id": …}`); `input_reference_file` sends image bytes as multipart.
#[derive(Debug, Clone, Default, Serialize)]
pub struct VideoCreateParams {
    pub model: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub prompt: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub seconds: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub size: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub input_reference: Option<Value>,
    #[serde(skip)]
    pub input_reference_file: Option<FileData>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub webhook_url: Option<String>,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    pub metadata: BTreeMap<String, String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub user: Option<String>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_cost_estimate: Option<Money>,
    /// Further body members.
    #[serde(skip)]
    pub extra: Extra,
}

/// Pages of `GET /v1/videos`.
#[derive(Debug, Clone, Default)]
pub struct VideoListParams {
    /// The `last_id` of the previous page.
    pub after: Option<String>,
    pub limit: Option<u32>,
    /// `asc` or `desc`.
    pub order: Option<String>,
}

/// An Anthropic Messages request.
#[derive(Debug, Clone, Default, Serialize)]
pub struct MessageParams {
    pub model: String,
    pub max_tokens: i64,
    pub messages: Vec<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub system: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub temperature: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub top_p: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub top_k: Option<i64>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub stop_sequences: Vec<String>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub tools: Vec<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tool_choice: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub metadata: Option<Object>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_cost_estimate: Option<Money>,
    /// Further body members.
    #[serde(skip)]
    pub extra: Extra,
}

/// An OpenAI Responses request (stateless). `input` is a string or a list of input items.
#[derive(Debug, Clone, Default, Serialize)]
pub struct ResponseParams {
    pub model: String,
    pub input: Value,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub instructions: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_output_tokens: Option<i64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub temperature: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub top_p: Option<f64>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub tools: Vec<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tool_choice: Option<Value>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub text: Option<Object>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub reasoning: Option<Object>,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    pub metadata: BTreeMap<String, String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub user: Option<String>,
    /// Limits the cost estimate in USD, e.g. `"0.5000"` (the charge follows actual usage); `None`: no limit.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub max_cost_estimate: Option<Money>,
    /// Further body members.
    #[serde(skip)]
    pub extra: Extra,
}

/// Registers an upload.
#[derive(Debug, Clone, Default, Serialize)]
pub struct FileCreateParams {
    pub filename: String,
    pub content_type: String,
    pub size: i64,
    /// The hex SHA-256 of the content; required for the library.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub sha256: Option<String>,
    /// `"library"` keeps the file in the asset library until it is deleted; `None` (or `"input"`):
    /// a one-off input that expires.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub purpose: Option<String>,
    /// Library only: the folder path, segments separated by `/`; `None`: the top level.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub folder: Option<String>,
    /// Library only.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tags: Option<Vec<String>>,
}

/// The library options of [`Files::upload_with`](crate::Files::upload_with). The default uploads a
/// one-off input.
#[derive(Debug, Clone, Default)]
pub struct FileUploadOptions {
    /// `"library"` keeps the file in the asset library until it is deleted; `None`: a one-off
    /// input that expires.
    pub purpose: Option<String>,
    /// Library only: the folder path, segments separated by `/`.
    pub folder: Option<String>,
    /// Library only.
    pub tags: Option<Vec<String>>,
}

impl FileUploadOptions {
    /// An upload to the asset library (`purpose` `"library"`).
    pub fn library() -> Self {
        Self {
            purpose: Some("library".into()),
            ..Self::default()
        }
    }

    /// Sets the folder.
    pub fn folder(mut self, folder: impl Into<String>) -> Self {
        self.folder = Some(folder.into());
        self
    }

    /// Sets the tags.
    pub fn tags<T: Into<String>>(mut self, tags: impl IntoIterator<Item = T>) -> Self {
        self.tags = Some(tags.into_iter().map(Into::into).collect());
        self
    }
}

/// Filters of `GET /v1/files` (the asset library).
#[derive(Debug, Clone, Default)]
pub struct FileListParams {
    /// The `next_cursor` of the previous page.
    pub cursor: Option<String>,
    /// Page size.
    pub limit: Option<u32>,
    /// Only the files in this folder (`Some("")` is the top level); `None`: every folder.
    pub folder: Option<String>,
    /// With `folder`, include the folders below it.
    pub recursive: Option<bool>,
    /// `image`, `video`, `audio`, `3d` or `document`.
    pub r#type: Option<String>,
    pub tag: Option<String>,
    /// Only files whose name contains this text.
    pub q: Option<String>,
}

/// The body of `PATCH /v1/files/{id}`: only the members that are `Some` are sent.
#[derive(Debug, Clone, Default, Serialize)]
pub struct FileUpdateParams {
    /// The new name.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub filename: Option<String>,
    /// The new folder path; `Some("")` moves the file to the top level.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub folder: Option<String>,
    /// Replaces the tags; `Some(vec![])` clears them.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tags: Option<Vec<String>>,
}

/// Filters of `GET /v1/models`.
#[derive(Debug, Clone, Default)]
pub struct ModelListParams {
    pub modality: Option<String>,
    pub task_type: Option<String>,
    /// `en` or `zh-TW`: the language of names and descriptions.
    pub locale: Option<String>,
}
