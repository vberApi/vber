//! The API's resources. Get them from the [`Client`]: `client.tasks()`, `client.chat().completions()`, …
//! Every resource takes [`RequestOptions`] for its next calls with `.with_options(…)`.

use std::collections::{BTreeMap, VecDeque};
use std::path::{Path, PathBuf};
use std::time::Duration;

use bytes::Bytes;
use reqwest::{Method, Url};
use serde_json::Value;
use sha2::{Digest, Sha256};
use tokio::io::AsyncWriteExt;
use tokio::time::{Instant, sleep, timeout_at};

use crate::error::{Error, Result, header};
use crate::multipart;
use crate::params::*;
use crate::request::{Call, connection, idempotency_key, not_found, path_id, shown_host};
use crate::streaming::{ChatCompletionStream, Stream};
use crate::types::*;
use crate::{Client, RequestOptions};

/// The most redirects a result download follows.
const MAX_REDIRECTS: usize = 5;

/// The longest delay after a failed poll, a longer `Retry-After` included.
const MAX_POLL_RETRY_DELAY: Duration = Duration::from_secs(30);

/// Where a result download goes after its `hop`-th redirect (from 0): refused past
/// [`MAX_REDIRECTS`] and from https to http; errors name the host only, never the signed URL.
fn redirect_target(from: &Url, loc: &str, hop: usize) -> Result<Url> {
    if hop >= MAX_REDIRECTS {
        return Err(Error::invalid(format!(
            "too many redirects downloading the file from {}",
            shown_host(from)
        )));
    }
    let next = from
        .join(loc)
        .map_err(|_| Error::invalid(format!("bad redirect from {}", shown_host(from))))?;
    if from.scheme() == "https" && next.scheme() == "http" {
        return Err(Error::invalid(format!(
            "refusing a redirect from https to http downloading the file from {}",
            shown_host(from)
        )));
    }
    Ok(next)
}

macro_rules! resource {
    ($(#[$doc:meta])* $name:ident) => {
        $(#[$doc])*
        #[derive(Debug, Clone)]
        pub struct $name<'a> {
            c: &'a Client,
            o: RequestOptions,
        }

        impl<'a> $name<'a> {
            pub(crate) fn new(c: &'a Client, o: RequestOptions) -> Self {
                Self { c, o }
            }

            /// The same resource with `options` for its calls (idempotency key, timeout, retries,
            /// headers, `Prefer: wait`).
            pub fn with_options(mut self, options: RequestOptions) -> Self {
                self.o = options;
                self
            }
        }
    };
}

resource!(
    /// The model catalogue (public prices anonymously, the account's with a key).
    Models
);
resource!(
    /// The calling account.
    AccountResource
);
resource!(
    /// Chat endpoints.
    Chat
);
resource!(
    /// `/v1/chat/completions`.
    ChatCompletions
);
resource!(
    /// `/v1/embeddings`.
    Embeddings
);
resource!(
    /// Image generation and editing.
    Images
);
resource!(
    /// Speech and transcription.
    Audio
);
resource!(
    /// `/v1/audio/speech`.
    Speech
);
resource!(
    /// `/v1/audio/transcriptions`.
    Transcriptions
);
resource!(
    /// The unified asynchronous task API.
    Tasks
);
resource!(
    /// The OpenAI Videos-compatible API; every video is a task.
    Videos
);
resource!(
    /// Input files and the account's asset library.
    Files
);
resource!(
    /// The Anthropic Messages-compatible endpoint.
    Messages
);
resource!(
    /// The OpenAI Responses-compatible endpoint (stateless).
    Responses
);

async fn quote<P: Params>(c: &Client, o: &RequestOptions, path: &str, params: &P) -> Result<Quote> {
    let mut body =
        body_of(params).map_err(|e| Error::invalid(format!("encoding the request: {e}")))?;
    body.insert("dry_run".into(), Value::Bool(true));
    c.json(Call::post(path).json(&body)?, o).await
}

fn json_body<P: Params>(path: &str, params: &P) -> Result<Call> {
    let body = body_of(params).map_err(|e| Error::invalid(format!("encoding the request: {e}")))?;
    Call::post(path).json(&body)
}

async fn open_stream(
    c: &Client,
    o: &RequestOptions,
    path: &str,
    params: &impl Params,
) -> Result<(reqwest::Response, ResponseMeta)> {
    let mut body =
        body_of(params).map_err(|e| Error::invalid(format!("encoding the request: {e}")))?;
    body.insert("stream".into(), Value::Bool(true));
    let call = Call::post(path)
        .json(&body)?
        .header("accept", "text/event-stream")
        .streaming();
    let sent = c.send(call, o).await?;
    Ok((
        sent.response.expect("a stream call keeps its response"),
        sent.meta,
    ))
}

// ---- models, account -----------------------------------------------------------------------

impl Models<'_> {
    /// The catalogue.
    pub async fn list(&self, p: ModelListParams) -> Result<ModelList> {
        let call = Call::get("/v1/models")
            .query("modality", p.modality)
            .query("task_type", p.task_type)
            .query("locale", p.locale);
        self.c.json(call, &self.o).await
    }

    /// A model with its input and output schemas; `locale` (`en`, `zh-TW`) picks the language of
    /// its texts.
    pub async fn get(&self, id: &str, locale: Option<&str>) -> Result<ModelDetail> {
        let call = Call::get(format!("/v1/models/{}", path_id(id)?)).query("locale", locale);
        self.c.json(call, &self.o).await
    }
}

impl AccountResource<'_> {
    /// The balance, the available amount, every concurrency pool with what is in use and queued,
    /// and the calling key's limits.
    pub async fn get(&self) -> Result<Account> {
        self.c.json(Call::get("/v1/account"), &self.o).await
    }
}

// ---- chat, embeddings, compatibility surfaces ---------------------------------------------

impl<'a> Chat<'a> {
    /// `/v1/chat/completions`.
    pub fn completions(&self) -> ChatCompletions<'a> {
        ChatCompletions::new(self.c, self.o.clone())
    }
}

impl ChatCompletions<'_> {
    /// Creates a chat completion.
    pub async fn create(&self, p: ChatCompletionParams) -> Result<ChatCompletion> {
        self.c
            .json(json_body("/v1/chat/completions", &p)?, &self.o)
            .await
    }

    /// Streams a chat completion; the final chunk carries the usage and the charge.
    pub async fn create_stream(&self, p: ChatCompletionParams) -> Result<ChatCompletionStream> {
        let (resp, meta) = open_stream(self.c, &self.o, "/v1/chat/completions", &p).await?;
        Ok(ChatCompletionStream::new(resp, meta))
    }

    /// Prices the request (`dry_run`) without running or charging it.
    pub async fn quote(&self, p: ChatCompletionParams) -> Result<Quote> {
        quote(self.c, &self.o, "/v1/chat/completions", &p).await
    }
}

impl Embeddings<'_> {
    /// Creates embeddings.
    pub async fn create(&self, p: EmbeddingParams) -> Result<EmbeddingsResponse> {
        self.c.json(json_body("/v1/embeddings", &p)?, &self.o).await
    }

    /// Prices the request (`dry_run`).
    pub async fn quote(&self, p: EmbeddingParams) -> Result<Quote> {
        quote(self.c, &self.o, "/v1/embeddings", &p).await
    }
}

impl Messages<'_> {
    /// Creates a message.
    pub async fn create(&self, p: MessageParams) -> Result<Message> {
        self.c.json(json_body("/v1/messages", &p)?, &self.o).await
    }

    /// Streams named events (`message_start` … `message_stop`).
    pub async fn create_stream(&self, p: MessageParams) -> Result<Stream<StreamEvent>> {
        let (resp, meta) = open_stream(self.c, &self.o, "/v1/messages", &p).await?;
        Ok(Stream::new(resp, meta))
    }

    /// Prices the request (`dry_run`).
    pub async fn quote(&self, p: MessageParams) -> Result<Quote> {
        quote(self.c, &self.o, "/v1/messages", &p).await
    }
}

impl Responses<'_> {
    /// Creates a response.
    pub async fn create(&self, p: ResponseParams) -> Result<Response> {
        self.c.json(json_body("/v1/responses", &p)?, &self.o).await
    }

    /// Streams `response.*` events.
    pub async fn create_stream(&self, p: ResponseParams) -> Result<Stream<StreamEvent>> {
        let (resp, meta) = open_stream(self.c, &self.o, "/v1/responses", &p).await?;
        Ok(Stream::new(resp, meta))
    }

    /// Prices the request (`dry_run`).
    pub async fn quote(&self, p: ResponseParams) -> Result<Quote> {
        quote(self.c, &self.o, "/v1/responses", &p).await
    }
}

// ---- images, audio ----------------------------------------------------------------------------

impl Images<'_> {
    /// Creates images synchronously.
    pub async fn generate(&self, p: ImageGenerateParams) -> Result<ImagesResponse> {
        self.c
            .json(json_body("/v1/images/generations", &p)?, &self.o)
            .await
    }

    /// Prices a generation (`dry_run`).
    pub async fn quote(&self, p: ImageGenerateParams) -> Result<Quote> {
        quote(self.c, &self.o, "/v1/images/generations", &p).await
    }

    /// Edits images: URL inputs are sent as JSON, file inputs as multipart.
    pub async fn edit(&self, p: ImageEditParams) -> Result<ImagesResponse> {
        if p.image_files.is_empty() && p.mask_file.is_none() {
            let mut body = Object::new();
            body.insert("model".into(), p.model.into());
            body.insert("prompt".into(), p.prompt.into());
            let image = if p.image.len() == 1 {
                Value::String(p.image[0].clone())
            } else {
                p.image.into()
            };
            body.insert("image".into(), image);
            let mut opt = |k: &str, v: Option<Value>| {
                if let Some(v) = v {
                    body.insert(k.into(), v);
                }
            };
            opt("mask", p.mask.map(Value::from));
            opt("n", p.n.map(Value::from));
            opt("size", p.size.map(Value::from));
            opt("response_format", p.response_format.map(Value::from));
            opt("user", p.user.map(Value::from));
            opt("max_cost_estimate", p.max_cost_estimate.map(Value::from));
            for (k, v) in p.extra {
                body.entry(k).or_insert(v);
            }
            return self
                .c
                .json(Call::post("/v1/images/edits").json(&body)?, &self.o)
                .await;
        }
        let fields = BTreeMap::from([
            ("model", Some(p.model)),
            ("prompt", Some(p.prompt)),
            ("n", p.n.map(|n| n.to_string())),
            ("size", p.size),
            ("response_format", p.response_format),
            ("user", p.user),
            ("max_cost_estimate", p.max_cost_estimate),
        ]);
        let mut files = BTreeMap::from([("image", p.image_files.iter().collect::<Vec<_>>())]);
        if let Some(m) = &p.mask_file {
            files.insert("mask", vec![m]);
        }
        let (body, ctype) = multipart::encode(&fields, &p.extra, &files);
        let mut call = Call::post("/v1/images/edits");
        call.body = Some((body, ctype));
        self.c.json(call, &self.o).await
    }
}

impl<'a> Audio<'a> {
    /// `/v1/audio/speech`.
    pub fn speech(&self) -> Speech<'a> {
        Speech::new(self.c, self.o.clone())
    }

    /// `/v1/audio/transcriptions`.
    pub fn transcriptions(&self) -> Transcriptions<'a> {
        Transcriptions::new(self.c, self.o.clone())
    }
}

impl Speech<'_> {
    /// Synthesises speech, streamed; the charge is `meta().cost` (`X-Cost`).
    pub async fn create(&self, p: SpeechParams) -> Result<BinaryResponse> {
        let call = json_body("/v1/audio/speech", &p)?
            .header("accept", "audio/*")
            .streaming();
        let sent = self.c.send(call, &self.o).await?;
        Ok(BinaryResponse::new(
            sent.response.expect("a stream call keeps its response"),
            sent.meta,
        ))
    }

    /// Prices a synthesis (`dry_run`).
    pub async fn quote(&self, p: SpeechParams) -> Result<Quote> {
        quote(self.c, &self.o, "/v1/audio/speech", &p).await
    }
}

fn transcription_call(p: &TranscriptionParams) -> Call {
    let fields = BTreeMap::from([
        ("model", Some(p.model.clone())),
        ("language", p.language.clone()),
        ("prompt", p.prompt.clone()),
        ("response_format", p.response_format.clone()),
        ("temperature", p.temperature.map(|t| t.to_string())),
        ("user", p.user.clone()),
        ("max_cost_estimate", p.max_cost_estimate.clone()),
    ]);
    let (body, ctype) = multipart::encode(
        &fields,
        &p.extra,
        &BTreeMap::from([("file", vec![&p.file])]),
    );
    let mut call = Call::post("/v1/audio/transcriptions");
    call.body = Some((body, ctype));
    call
}

impl Transcriptions<'_> {
    /// Transcribes audio (`json` or `verbose_json`). Use [`create_text`](Self::create_text) for
    /// `text`, `srt` and `vtt`.
    pub async fn create(&self, p: TranscriptionParams) -> Result<TranscriptionResponse> {
        self.c.json(transcription_call(&p), &self.o).await
    }

    /// Transcribes audio into plain text (`response_format` `text`, `srt` or `vtt`; default `text`).
    pub async fn create_text(&self, mut p: TranscriptionParams) -> Result<String> {
        if p.response_format.is_none() {
            p.response_format = Some("text".into());
        }
        let sent = self.c.send(transcription_call(&p), &self.o).await?;
        Ok(String::from_utf8_lossy(&sent.body).into_owned())
    }
}

// ---- binary results -----------------------------------------------------------------------------

/// A streamed binary body (speech audio, a downloaded result). Dropping it closes the connection.
#[derive(Debug)]
pub struct BinaryResponse {
    response: reqwest::Response,
    content_type: Option<String>,
    url: String,
    meta: ResponseMeta,
}

impl BinaryResponse {
    fn new(response: reqwest::Response, meta: ResponseMeta) -> BinaryResponse {
        let content_type = header(response.headers(), "content-type");
        let url = response.url().to_string();
        BinaryResponse {
            response,
            content_type,
            url,
            meta,
        }
    }

    /// The `Content-Type` of the bytes.
    pub fn content_type(&self) -> Option<&str> {
        self.content_type.as_deref()
    }

    /// The URL the bytes came from.
    pub fn url(&self) -> &str {
        &self.url
    }

    /// The transport facts (`cost` for speech).
    pub fn meta(&self) -> &ResponseMeta {
        &self.meta
    }

    /// The next chunk of the body; `None` at its end.
    pub async fn chunk(&mut self) -> Result<Option<Bytes>> {
        self.response
            .chunk()
            .await
            .map_err(|e| connection(false, Some(e), self.meta.idempotency_key.clone()))
    }

    /// Reads the whole body.
    pub async fn bytes(self) -> Result<Bytes> {
        self.response
            .bytes()
            .await
            .map_err(|e| connection(false, Some(e), self.meta.idempotency_key))
    }

    /// Streams the body into the file at `path`, replacing one already there; returns the bytes
    /// written. The file appears only once it is complete: a transfer cut off leaves `path` as it was.
    pub async fn save(mut self, path: impl AsRef<Path>) -> Result<u64> {
        // Replace the file, not a link to it.
        let path = match tokio::fs::canonicalize(&path).await {
            Ok(target) => target,
            Err(_) => path.as_ref().to_path_buf(),
        };
        let old = tokio::fs::metadata(&path).await.ok();
        if old.as_ref().is_some_and(|m| !m.is_file()) {
            // A device or a pipe cannot be replaced.
            let mut file = tokio::fs::OpenOptions::new()
                .write(true)
                .open(&path)
                .await?;
            return self.write_to(&mut file).await;
        }
        let tmp = TempFile(path.with_file_name(format!(".vber-{}.part", idempotency_key())));
        let opened = tokio::fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .open(&tmp.0)
            .await;
        let mut file = match opened {
            Ok(file) => file,
            Err(e) if old.is_some() && e.kind() == std::io::ErrorKind::PermissionDenied => {
                // A directory that lets nobody create a file in it, holding a file that can be
                // written: write that file in place (a transfer cut off then leaves it partial).
                let Ok(mut file) = tokio::fs::OpenOptions::new()
                    .write(true)
                    .truncate(true)
                    .open(&path)
                    .await
                else {
                    return Err(e.into());
                };
                return self.write_to(&mut file).await;
            }
            Err(e) => return Err(e.into()),
        };
        let written = self.write_to(&mut file).await;
        // Closed before the rename, or before the removal on failure (Windows keeps an open file).
        drop(file.into_std().await);
        let n = written?;
        if let Some(m) = old {
            tokio::fs::set_permissions(&tmp.0, m.permissions()).await?;
        }
        tokio::fs::rename(&tmp.0, &path).await?;
        Ok(n)
    }

    async fn write_to(&mut self, file: &mut tokio::fs::File) -> Result<u64> {
        let mut n = 0u64;
        while let Some(chunk) = self.chunk().await? {
            file.write_all(&chunk).await?;
            n += chunk.len() as u64;
        }
        file.flush().await?;
        Ok(n)
    }
}

/// Removes an unfinished file, also when the future writing it is dropped; once the file is renamed
/// there is nothing left to remove.
struct TempFile(PathBuf);

impl Drop for TempFile {
    fn drop(&mut self) {
        let _ = std::fs::remove_file(&self.0);
    }
}

impl Client {
    /// Fetches a result URL without the API key or default headers, following its redirects (at
    /// most [`MAX_REDIRECTS`], never from https to http).
    pub(crate) async fn download(&self, url: &str, o: &RequestOptions) -> Result<BinaryResponse> {
        let mut target =
            Url::parse(url).map_err(|_| Error::invalid(format!("refusing to download {url:?}")))?;
        let mut hop = 0;
        loop {
            if !matches!(target.scheme(), "http" | "https") {
                return Err(Error::invalid(format!("refusing to download {target}")));
            }
            let mut call = Call::get(target.as_str()).streaming();
            call.external = true;
            call.redirect = true;
            let sent = self.send(call, o).await?;
            let resp = sent.response.expect("a stream call keeps its response");
            if !resp.status().is_redirection() {
                return Ok(BinaryResponse::new(resp, sent.meta));
            }
            let loc = header(resp.headers(), "location").ok_or_else(|| {
                not_found(resp.status().as_u16(), "a redirect without a Location")
            })?;
            target = redirect_target(&target, &loc, hop)?;
            hop += 1;
        }
    }

    /// Sends a content call of the API (`/v1/videos/{id}/content`, `/v1/files/{id}/content`) and
    /// follows the redirect it answers with through [`Client::download`], so the API key never
    /// leaves for the storage. `missing` replaces the message of the API's own 404;
    /// `no_redirect` makes the error of an answer without a `Location` from its status.
    pub(crate) async fn download_redirect(
        &self,
        mut call: Call,
        o: &RequestOptions,
        missing: Option<&str>,
        no_redirect: impl FnOnce(u16) -> Error,
    ) -> Result<BinaryResponse> {
        call.redirect = true;
        let sent = match (self.send(call, o).await, missing) {
            (Err(Error::Api(mut e)), Some(message)) if e.status == 404 => {
                e.message = message.into();
                return Err(Error::Api(e));
            }
            (sent, _) => sent?,
        };
        let loc =
            header(&sent.meta.headers, "location").ok_or_else(|| no_redirect(sent.meta.status))?;
        let base = Url::parse(&format!("{}/", self.inner.base_url))
            .map_err(|_| Error::invalid("bad base URL"))?;
        let target = base
            .join(&loc)
            .map_err(|_| Error::invalid(format!("bad redirect {loc:?}")))?;
        self.download(target.as_str(), o).await
    }
}

// ---- tasks ----------------------------------------------------------------------------------

/// The callback of [`WaitOptions::on_update`].
pub type OnUpdate<'f> = Box<dyn FnMut(&Task) + Send + 'f>;

/// Tunes [`Tasks::wait`] and [`Tasks::run`]. Defaults: wait at most 10 minutes, poll after 1 s,
/// then ×1.5 up to 10 s.
#[derive(Default)]
pub struct WaitOptions<'f> {
    /// The longest wait.
    pub max_wait: Option<Duration>,
    /// The first interval between polls.
    pub poll_interval: Option<Duration>,
    /// The longest interval between polls.
    pub max_poll_interval: Option<Duration>,
    /// Called with every state seen while waiting, the first one included: show `status`, and
    /// `queue_position` while the task is queued.
    pub on_update: Option<OnUpdate<'f>>,
}

impl std::fmt::Debug for WaitOptions<'_> {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("WaitOptions")
            .field("max_wait", &self.max_wait)
            .field("poll_interval", &self.poll_interval)
            .field("max_poll_interval", &self.max_poll_interval)
            .field("on_update", &self.on_update.is_some())
            .finish()
    }
}

impl<'f> WaitOptions<'f> {
    /// The defaults.
    pub fn new() -> Self {
        Self::default()
    }

    /// Sets the longest wait.
    pub fn max_wait(mut self, d: Duration) -> Self {
        self.max_wait = Some(d);
        self
    }

    /// Sets the first interval between polls.
    pub fn poll_interval(mut self, d: Duration) -> Self {
        self.poll_interval = Some(d);
        self
    }

    /// Sets the longest interval between polls.
    pub fn max_poll_interval(mut self, d: Duration) -> Self {
        self.max_poll_interval = Some(d);
        self
    }

    /// Calls `f` with every state seen while waiting.
    pub fn on_update(mut self, f: impl FnMut(&Task) + Send + 'f) -> Self {
        self.on_update = Some(Box::new(f));
        self
    }

    fn intervals(&self) -> (Duration, Duration, Duration) {
        let max_wait = self
            .max_wait
            .filter(|d| !d.is_zero())
            .unwrap_or(Duration::from_secs(600));
        let poll = self
            .poll_interval
            .filter(|d| !d.is_zero())
            .unwrap_or(Duration::from_secs(1));
        let max_poll = self
            .max_poll_interval
            .filter(|d| *d >= poll)
            .unwrap_or_else(|| Duration::from_secs(10).max(poll));
        (max_wait, poll, max_poll)
    }
}

impl<'a> Tasks<'a> {
    /// Creates a task. It starts at once when its concurrency pool has a free slot; otherwise it
    /// is accepted as `queued` with a `queue_position` and starts in order. A full queue fails with
    /// [`ErrorKind::QueueFull`](crate::ErrorKind::QueueFull) (nothing created or charged).
    /// [`RequestOptions::wait`] blocks up to 60 s for it to finish.
    pub async fn create(&self, p: TaskCreateParams) -> Result<Task> {
        self.c.json(json_body("/v1/tasks", &p)?, &self.o).await
    }

    /// What the task would authorize (`dry_run`); nothing runs or is charged.
    pub async fn quote(&self, p: TaskCreateParams) -> Result<Quote> {
        quote(self.c, &self.o, "/v1/tasks", &p).await
    }

    /// Retrieves a task.
    pub async fn get(&self, id: &str) -> Result<Task> {
        self.c
            .json(Call::get(format!("/v1/tasks/{}", path_id(id)?)), &self.o)
            .await
    }

    /// One page of tasks, newest first.
    pub async fn list(&self, p: &TaskListParams) -> Result<TaskList> {
        let call = Call::get("/v1/tasks")
            .query("limit", p.limit)
            .query("cursor", p.cursor.as_deref())
            .query("status", p.status.as_ref().map(TaskStatus::as_str))
            .query("model", p.model.as_deref())
            .query("created_after", p.created_after)
            .query("created_before", p.created_before);
        self.c.json(call, &self.o).await
    }

    /// Every task across pages, fetched lazily:
    /// `while let Some(task) = pages.next().await { let task = task?; … }`.
    pub fn list_all(&self, p: TaskListParams) -> TaskPager<'a> {
        TaskPager {
            tasks: self.clone(),
            params: p,
            page: VecDeque::new(),
            done: false,
        }
    }

    /// Cancels a task that is still queued: it never starts, its authorized amount is released in
    /// full and nothing is charged; returns the canceled task (also when it was canceled already).
    /// A task that has started or finished fails with
    /// [`ErrorKind::TaskNotCancellable`](crate::ErrorKind::TaskNotCancellable) and is not affected.
    pub async fn cancel(&self, id: &str) -> Result<Task> {
        self.c
            .json(
                Call::post(format!("/v1/tasks/{}/cancel", path_id(id)?)),
                &self.o,
            )
            .await
    }

    /// Polls until the task is terminal (succeeded, failed or canceled) and returns it. A queued
    /// task is waited for like a running one. After `max_wait` it fails with
    /// [`Error::WaitTimeout`] and the task carries on: cancel it if it is no longer wanted (free
    /// while queued).
    ///
    /// A poll that fails on the connection, a timeout, 408, 429 or any 5xx does not end the wait,
    /// unless 5 minutes pass without a good answer: then its error is returned. Every error names
    /// the task: [`Error::task_id`].
    pub async fn wait(&self, id: &str, mut w: WaitOptions<'_>) -> Result<Task> {
        path_id(id)?;
        let deadline = crate::time::deadline(w.intervals().0);
        self.wait_task(id, None, &mut w, deadline).await
    }

    /// Polls the task until it is terminal. `task` is the state known so far; `None` polls at once.
    async fn wait_task(
        &self,
        id: &str,
        mut task: Option<Task>,
        w: &mut WaitOptions<'_>,
        deadline: Instant,
    ) -> Result<Task> {
        let (_, mut interval, max_poll) = w.intervals();
        let polls = Tasks::new(
            self.c,
            RequestOptions {
                wait: None,
                idempotency_key: None,
                ..self.o.clone()
            },
        );
        let grace = self.c.inner.poll_grace;
        let mut last_good = Instant::now();
        let mut last_err: Option<Error> = None;
        if let (Some(f), Some(t)) = (w.on_update.as_mut(), &task) {
            f(t);
        }
        loop {
            if let Some(t) = task.take_if(|t| t.status.is_terminal()) {
                return Ok(t);
            }
            let give_up = last_good + grace;
            let now = Instant::now();
            if task.is_some() || last_err.is_some() {
                if now >= deadline {
                    let last = task.unwrap_or_else(|| Task::new(id, TaskStatus::default()));
                    return Err(Error::WaitTimeout(Box::new(last)));
                }
                let mut delay = interval;
                if let Some(e) = last_err.take() {
                    if now >= give_up {
                        return Err(e);
                    }
                    delay = delay
                        .max(e.api().and_then(|e| e.retry_after).unwrap_or_default())
                        .min(MAX_POLL_RETRY_DELAY)
                        .min(give_up - now);
                }
                sleep(delay.min(deadline - now)).await;
                interval = max_poll.min(interval.mul_f64(1.5));
            }
            // A stalled poll does not outlive the wait, but always has a little time.
            let cut = deadline.min(give_up).max(Instant::now() + grace / 30);
            let polled = match timeout_at(cut, polls.get(id)).await {
                Ok(polled) => polled,
                Err(_) => Err(connection(true, None, None)),
            };
            match polled.map_err(|e| e.with_task_id(id)) {
                Ok(t) => {
                    if let Some(f) = w.on_update.as_mut() {
                        f(&t);
                    }
                    task = Some(t);
                    last_good = Instant::now();
                }
                Err(e) if e.is_transient() => last_err = Some(e),
                Err(e) => return Err(e),
            }
        }
    }

    /// Creates the task and returns it once succeeded: `Prefer: wait` first, then polling
    /// (`on_update` sees every state, a queued one with its `queue_position`). Fails with
    /// [`Error::TaskFailed`] for failed / canceled (code `queue_timeout` when it never started:
    /// not charged) and [`Error::WaitTimeout`] after `max_wait`, leaving the task running or queued.
    /// Failed polls are treated as by [`wait`](Self::wait). An error with an [`Error::task_id`] means
    /// the task exists: pick it up with `wait` instead of running it again.
    pub async fn run(&self, p: TaskCreateParams, mut w: WaitOptions<'_>) -> Result<Task> {
        let max_wait = w.intervals().0;
        let deadline = crate::time::deadline(max_wait);
        let mut o = self.o.clone();
        if o.wait.is_none() {
            o.wait = Some(max_wait.as_secs_f64().round().clamp(1.0, 60.0) as u32);
        }
        let task = Tasks::new(self.c, o).create(p).await?;
        let id = task.id.clone();
        let task = self.wait_task(&id, Some(task), &mut w, deadline).await?;
        if task.status != TaskStatus::Succeeded {
            return Err(Error::TaskFailed(Box::new(task)));
        }
        Ok(task)
    }

    /// Streams a result file of a succeeded task (`index` into [`Task::output_files`]). The API key
    /// never reaches the CDN.
    pub async fn download(&self, task: &Task, index: usize) -> Result<BinaryResponse> {
        if task.status != TaskStatus::Succeeded {
            return Err(Error::invalid(format!(
                "task {} is {}; only succeeded tasks have results",
                task.id, task.status
            )));
        }
        let urls = task.output_urls();
        let url = urls.get(index).ok_or_else(|| {
            Error::invalid(format!(
                "task {} has no result file at index {index}",
                task.id
            ))
        })?;
        self.fetch(url).await
    }

    /// Fetches a result file of a task: from the CDN, so without the API key.
    pub(crate) async fn fetch(&self, url: &str) -> Result<BinaryResponse> {
        self.c.download(url, &self.o).await
    }

    /// Writes the main result file of a succeeded task to `path`; returns the bytes written.
    pub async fn download_to(&self, task: &Task, path: impl AsRef<Path>) -> Result<u64> {
        self.download(task, 0).await?.save(path).await
    }
}

/// Every task across pages, newest first. Each page is fetched when the previous one is used up.
#[derive(Debug)]
pub struct TaskPager<'a> {
    tasks: Tasks<'a>,
    params: TaskListParams,
    page: VecDeque<Task>,
    done: bool,
}

impl TaskPager<'_> {
    /// The next task; `None` after the last one.
    pub async fn next(&mut self) -> Option<Result<Task>> {
        loop {
            if let Some(t) = self.page.pop_front() {
                return Some(Ok(t));
            }
            if self.done {
                return None;
            }
            match self.tasks.list(&self.params).await {
                Ok(page) => {
                    self.page.extend(page.data);
                    match page.next_cursor.filter(|c| !c.is_empty()) {
                        Some(c) => self.params.cursor = Some(c),
                        None => self.done = true,
                    }
                }
                Err(e) => {
                    self.done = true;
                    return Some(Err(e));
                }
            }
        }
    }
}

// ---- videos ---------------------------------------------------------------------------------

impl<'a> Videos<'a> {
    /// Creates a video ([`RequestOptions::wait`] blocks up to 60 s).
    pub async fn create(&self, p: VideoCreateParams) -> Result<Video> {
        let Some(file) = &p.input_reference_file else {
            return self.c.json(json_body("/v1/videos", &p)?, &self.o).await;
        };
        let fields = BTreeMap::from([
            ("model", Some(p.model.clone())),
            ("prompt", p.prompt.clone()),
            ("seconds", p.seconds.clone()),
            ("size", p.size.clone()),
            ("webhook_url", p.webhook_url.clone()),
            ("user", p.user.clone()),
            ("max_cost_estimate", p.max_cost_estimate.clone()),
        ]);
        let mut extra = p.extra.clone();
        if !p.metadata.is_empty() {
            extra.insert(
                "metadata".into(),
                serde_json::to_value(&p.metadata).unwrap_or_default(),
            );
        }
        let (body, ctype) = multipart::encode(
            &fields,
            &extra,
            &BTreeMap::from([("input_reference", vec![file])]),
        );
        let mut call = Call::post("/v1/videos");
        call.body = Some((body, ctype));
        self.c.json(call, &self.o).await
    }

    /// Prices a video (`dry_run`).
    pub async fn quote(&self, p: VideoCreateParams) -> Result<Quote> {
        quote(self.c, &self.o, "/v1/videos", &p).await
    }

    /// Retrieves a video.
    pub async fn get(&self, id: &str) -> Result<Video> {
        self.c
            .json(Call::get(format!("/v1/videos/{}", path_id(id)?)), &self.o)
            .await
    }

    /// One page of videos.
    pub async fn list(&self, p: &VideoListParams) -> Result<VideoList> {
        let call = Call::get("/v1/videos")
            .query("after", p.after.as_deref())
            .query("order", p.order.as_deref())
            .query("limit", p.limit);
        self.c.json(call, &self.o).await
    }

    /// Every video across pages, fetched lazily.
    pub fn list_all(&self, p: VideoListParams) -> VideoPager<'a> {
        VideoPager {
            videos: self.clone(),
            params: p,
            page: VecDeque::new(),
            done: false,
        }
    }

    /// Removes a finished video's files, or cancels one still queued (not charged). A video that
    /// has started fails with [`ErrorKind::TaskNotCancellable`](crate::ErrorKind::TaskNotCancellable)
    /// until it completes.
    pub async fn delete(&self, id: &str) -> Result<VideoDeleted> {
        self.c
            .json(
                Call::new(Method::DELETE, format!("/v1/videos/{}", path_id(id)?)),
                &self.o,
            )
            .await
    }

    /// Streams the MP4 (`None` or `Some("video")`) or the `"thumbnail"`. The SDK follows the
    /// redirect to the CDN itself, without the API key.
    pub async fn download_content(
        &self,
        id: &str,
        variant: Option<&str>,
    ) -> Result<BinaryResponse> {
        let call = Call::get(format!("/v1/videos/{}/content", path_id(id)?))
            .query("variant", variant.filter(|v| *v != "video"));
        self.c
            .download_redirect(call, &self.o, None, |status| {
                not_found(status, "expected a redirect to the video file")
            })
            .await
    }
}

/// Every video across pages.
#[derive(Debug)]
pub struct VideoPager<'a> {
    videos: Videos<'a>,
    params: VideoListParams,
    page: VecDeque<Video>,
    done: bool,
}

impl VideoPager<'_> {
    /// The next video; `None` after the last one.
    pub async fn next(&mut self) -> Option<Result<Video>> {
        loop {
            if let Some(v) = self.page.pop_front() {
                return Some(Ok(v));
            }
            if self.done {
                return None;
            }
            match self.videos.list(&self.params).await {
                Ok(page) => {
                    self.page.extend(page.data);
                    match page.last_id.filter(|_| page.has_more) {
                        Some(id) => self.params.after = Some(id),
                        None => self.done = true,
                    }
                }
                Err(e) => {
                    self.done = true;
                    return Some(Err(e));
                }
            }
        }
    }
}

// ---- files ----------------------------------------------------------------------------------

impl<'a> Files<'a> {
    /// Registers a file and returns its pre-signed upload instructions (`upload`). With `purpose`
    /// `"library"` (which needs `sha256`) a file the library already holds comes back as it is,
    /// without `upload`: there is nothing to send.
    pub async fn create(&self, p: FileCreateParams) -> Result<File> {
        self.c
            .json(Call::post("/v1/files").json(&p)?, &self.o)
            .await
    }

    /// Retrieves a file.
    pub async fn get(&self, id: &str) -> Result<File> {
        self.c
            .json(Call::get(format!("/v1/files/{}", path_id(id)?)), &self.o)
            .await
    }

    /// One page of the asset library, newest first.
    pub async fn list(&self, p: &FileListParams) -> Result<FileList> {
        let mut call = Call::get("/v1/files")
            .query("limit", p.limit)
            .query("cursor", p.cursor.as_deref());
        // An empty folder is the top level: it is sent, unlike the other empty filters.
        if let Some(folder) = &p.folder {
            call.query.push(("folder", folder.clone()));
        }
        let call = call
            .query("recursive", p.recursive)
            .query("type", p.r#type.as_deref())
            .query("tag", p.tag.as_deref())
            .query("q", p.q.as_deref());
        self.c.json(call, &self.o).await
    }

    /// Every file of the asset library across pages, fetched lazily:
    /// `while let Some(file) = pages.next().await { let file = file?; … }`.
    pub fn list_all(&self, p: FileListParams) -> FilePager<'a> {
        FilePager {
            files: self.clone(),
            params: p,
            page: VecDeque::new(),
            done: false,
        }
    }

    /// Renames, moves (`folder`; `Some("")` is the top level) or re-tags a library file.
    pub async fn update(&self, id: &str, p: FileUpdateParams) -> Result<File> {
        let call = Call::new(Method::PATCH, format!("/v1/files/{}", path_id(id)?)).json(&p)?;
        self.c.json(call, &self.o).await
    }

    /// Deletes a file and its content at once.
    pub async fn delete(&self, id: &str) -> Result<FileDeleted> {
        self.c
            .json(
                Call::new(Method::DELETE, format!("/v1/files/{}", path_id(id)?)),
                &self.o,
            )
            .await
    }

    /// What the asset library holds against what it may hold, with its folders, and whether the
    /// account has opened it (`enabled`). While it is not open, `min_paid` is the total the account
    /// must have paid before it can open it, `paid` what it has paid so far and `eligible` whether
    /// [`enable`](Self::enable) would succeed now.
    pub async fn usage(&self) -> Result<FileUsage> {
        self.c.json(Call::get("/v1/files/usage"), &self.o).await
    }

    /// Opens the account's asset library; nothing can be added to it before. Done once per account
    /// and free; opening an open library changes nothing. An account that has not paid `min_paid`
    /// in total yet is refused with a bad-request error (`invalid_parameter`) whose message names
    /// both amounts. `upload` never opens the library for you.
    pub async fn enable(&self) -> Result<FileUsage> {
        self.c.json(Call::post("/v1/files/enable"), &self.o).await
    }

    /// Streams the content of a library file. The API answers with a redirect to a short-lived
    /// storage link; the SDK follows it itself, without the API key.
    pub async fn download_content(&self, id: &str) -> Result<BinaryResponse> {
        let call = Call::get(format!("/v1/files/{}/content", path_id(id)?));
        self.c
            .download_redirect(call, &self.o, Some("no content for this file"), |status| {
                Error::invalid(format!(
                    "expected a redirect to the file, got HTTP {status}"
                ))
            })
            .await
    }

    /// Registers the bytes (with their SHA-256), uploads them to the pre-signed URL without the
    /// API key and waits until the file is ready (up to 60 s). Pass the file's `url` (or its `id`)
    /// to any URL input parameter.
    pub async fn upload(
        &self,
        filename: &str,
        content_type: &str,
        data: impl Into<Bytes>,
    ) -> Result<File> {
        self.upload_with(filename, content_type, data, FileUploadOptions::default())
            .await
    }

    /// [`upload`](Self::upload) with the library options. With
    /// [`FileUploadOptions::library`] the file is kept until it is deleted, and bytes the library
    /// already holds are not sent again: that file is returned.
    pub async fn upload_with(
        &self,
        filename: &str,
        content_type: &str,
        data: impl Into<Bytes>,
        options: FileUploadOptions,
    ) -> Result<File> {
        if content_type.is_empty() {
            return Err(Error::invalid(
                "upload needs a content type (e.g. image/png)",
            ));
        }
        let data: Bytes = data.into();
        let sha256 = crate::webhooks::hex(&Sha256::digest(&data));
        let library = options.purpose.as_deref() == Some("library");
        let file = self
            .create(FileCreateParams {
                filename: filename.into(),
                content_type: content_type.into(),
                size: data.len() as i64,
                sha256: Some(sha256),
                purpose: options.purpose,
                folder: options.folder,
                tags: options.tags,
            })
            .await?;
        match &file.upload {
            Some(upload) => {
                let method = Method::from_bytes(upload.method.as_bytes()).map_err(|_| {
                    Error::invalid(format!("bad upload method {:?}", upload.method))
                })?;
                let mut put = Call::new(method, upload.url.clone());
                put.external = true;
                put.body = Some((data, String::new()));
                put.headers = upload
                    .headers
                    .iter()
                    .map(|(k, v)| (k.clone(), v.clone()))
                    .collect();
                self.c.send(put, &self.o).await?;
            }
            None if !library => return Err(Error::invalid("the file has no upload instructions")),
            // No upload instructions: the library already holds these bytes, there is nothing to send.
            None if file.status == "ready" => return Ok(file),
            None => {}
        }
        let deadline = Instant::now() + Duration::from_secs(60);
        let mut interval = Duration::from_millis(250);
        loop {
            let current = self.get(&file.id).await?;
            match current.status.as_str() {
                "ready" => return Ok(current),
                "rejected" => return Err(Error::FileRejected(Box::new(current))),
                _ => {}
            }
            if Instant::now() >= deadline {
                return Err(Error::invalid(format!(
                    "file {} is still {} after the wait",
                    current.id, current.status
                )));
            }
            sleep(interval).await;
            interval = (interval * 2).min(Duration::from_secs(2));
        }
    }
}

/// Every file of the asset library across pages, newest first.
#[derive(Debug)]
pub struct FilePager<'a> {
    files: Files<'a>,
    params: FileListParams,
    page: VecDeque<File>,
    done: bool,
}

impl FilePager<'_> {
    /// The next file; `None` after the last one.
    pub async fn next(&mut self) -> Option<Result<File>> {
        loop {
            if let Some(f) = self.page.pop_front() {
                return Some(Ok(f));
            }
            if self.done {
                return None;
            }
            match self.files.list(&self.params).await {
                Ok(page) => {
                    self.page.extend(page.data);
                    match page.next_cursor.filter(|c| !c.is_empty()) {
                        Some(c) => self.params.cursor = Some(c),
                        None => self.done = true,
                    }
                }
                Err(e) => {
                    self.done = true;
                    return Some(Err(e));
                }
            }
        }
    }
}

#[cfg(test)]
mod redirect_tests {
    use super::*;

    /// Result downloads follow at most five redirects and never from https to http, like every SDK.
    #[test]
    fn result_download_redirects() {
        let from = Url::parse("https://CDN.Example/a?sig=secret").unwrap();
        assert_eq!(
            redirect_target(&from, "/b", 4).unwrap().as_str(),
            "https://cdn.example/b"
        );
        assert_eq!(
            redirect_target(&from, "https://other.example/c", 0)
                .unwrap()
                .as_str(),
            "https://other.example/c"
        );
        let too_many = redirect_target(&from, "/b", 5).unwrap_err().to_string();
        assert!(
            too_many.contains("too many redirects downloading the file from cdn.example"),
            "{too_many}"
        );
        let down = redirect_target(&from, "http://cdn.example/b?sig=secret", 0)
            .unwrap_err()
            .to_string();
        assert!(
            down.contains(
                "refusing a redirect from https to http downloading the file from cdn.example"
            ),
            "{down}"
        );
        assert!(!down.contains("secret") && !too_many.contains("secret"));
        let plain = Url::parse("http://cdn.example/a").unwrap();
        assert!(redirect_target(&plain, "https://cdn.example/b", 0).is_ok());
        assert!(redirect_target(&plain, "http://cdn.example/b", 0).is_ok());
    }
}
