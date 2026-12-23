//! Server-sent events: the parser, typed streams, and the chat completion accumulator.

use std::collections::{BTreeMap, VecDeque};
use std::marker::PhantomData;

use serde_json::Value;

use crate::error::{ApiError, Error, Result};
use crate::request::connection;
use crate::types::{
    ChatCompletion, ChatCompletionChoice, ChatCompletionChunk, ChatCompletionMessage, ChatToolCall,
    ChatUsage, ResponseMeta, StreamEvent,
};

/// One parsed SSE event.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct ServerSentEvent {
    /// The `event:` field; empty when absent.
    pub event: String,
    /// The `data:` lines, joined with `\n`.
    pub data: String,
    /// The `id:` field; empty when absent.
    pub id: String,
}

/// An incremental event-stream parser (WHATWG rules: CR, LF and CRLF line ends, multi-line data,
/// comments). Feed it bytes as they arrive with [`push`](SseParser::push), take events with
/// [`next_event`](SseParser::next_event), and call [`finish`](SseParser::finish) at the end.
#[derive(Debug, Default)]
pub struct SseParser {
    line: Vec<u8>,
    skip_lf: bool,
    event: String,
    data: Vec<String>,
    id: String,
    seen: bool,
    ready: VecDeque<ServerSentEvent>,
}

impl SseParser {
    /// An empty parser.
    pub fn new() -> SseParser {
        SseParser::default()
    }

    /// Feeds bytes of the stream.
    pub fn push(&mut self, bytes: &[u8]) {
        for &b in bytes {
            if self.skip_lf {
                self.skip_lf = false;
                if b == b'\n' {
                    continue;
                }
            }
            match b {
                b'\n' => self.end_line(),
                b'\r' => {
                    self.end_line();
                    self.skip_lf = true;
                }
                _ => self.line.push(b),
            }
        }
    }

    /// Ends the stream: a last line without its terminator and a last event without its blank line
    /// still count.
    pub fn finish(&mut self) {
        if !self.line.is_empty() {
            self.end_line();
        }
        self.dispatch();
    }

    /// The next complete event, if one is ready.
    pub fn next_event(&mut self) -> Option<ServerSentEvent> {
        self.ready.pop_front()
    }

    fn dispatch(&mut self) {
        if self.seen {
            self.ready.push_back(ServerSentEvent {
                event: std::mem::take(&mut self.event),
                data: std::mem::take(&mut self.data).join("\n"),
                id: std::mem::take(&mut self.id),
            });
            self.seen = false;
        }
    }

    fn end_line(&mut self) {
        let line = String::from_utf8_lossy(&std::mem::take(&mut self.line)).into_owned();
        if line.is_empty() {
            self.dispatch();
            return;
        }
        if line.starts_with(':') {
            return;
        }
        let (field, value) = line.split_once(':').unwrap_or((&line, ""));
        let value = value.strip_prefix(' ').unwrap_or(value);
        match field {
            "data" => {
                self.data.push(value.to_string());
                self.seen = true;
            }
            "event" => {
                self.event = value.to_string();
                self.seen = true;
            }
            "id" => self.id = value.to_string(),
            _ => {}
        }
    }
}

/// An item of a stream, decoded from one event's data.
pub trait StreamItem: Sized {
    /// Decodes one event's data.
    fn from_event(data: &str) -> serde_json::Result<Self>;
}

impl StreamItem for ChatCompletionChunk {
    fn from_event(data: &str) -> serde_json::Result<Self> {
        serde_json::from_str(data)
    }
}

impl StreamItem for StreamEvent {
    fn from_event(data: &str) -> serde_json::Result<Self> {
        StreamEvent::from_json(data)
    }
}

fn is_error_event(ev: &ServerSentEvent) -> bool {
    if ev.event == "error" {
        return true;
    }
    if !ev.data.contains("\"error\"") {
        return false;
    }
    let Ok(Value::Object(head)) = serde_json::from_str::<Value>(&ev.data) else {
        return false;
    };
    let error = head.get("error").is_some_and(|e| !e.is_null());
    let typ = head.get("type");
    error && !head.contains_key("object") && typ.is_none_or(|t| t.as_str() == Some("error"))
}

/// A streamed response. Read it with `while let Some(item) = stream.next().await { … }`; an error
/// event in the stream ends it with the matching [`ApiError`] (status 0). Dropping the stream
/// closes the connection (the request is canceled server-side if still running).
pub struct Stream<T> {
    response: Option<reqwest::Response>,
    parser: SseParser,
    meta: ResponseMeta,
    done: bool,
    _item: PhantomData<fn() -> T>,
}

impl<T> std::fmt::Debug for Stream<T> {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("Stream")
            .field("meta", &self.meta)
            .field("done", &self.done)
            .finish()
    }
}

impl<T: StreamItem> Stream<T> {
    pub(crate) fn new(response: reqwest::Response, meta: ResponseMeta) -> Stream<T> {
        Stream {
            response: Some(response),
            parser: SseParser::new(),
            meta,
            done: false,
            _item: PhantomData,
        }
    }

    /// The transport facts of the streamed response.
    pub fn meta(&self) -> &ResponseMeta {
        &self.meta
    }

    fn end(&mut self) {
        self.done = true;
        self.response = None;
    }

    /// The next item; `None` at the end of the stream (and after an error).
    pub async fn next(&mut self) -> Option<Result<T>> {
        loop {
            if self.done {
                return None;
            }
            if let Some(ev) = self.parser.next_event() {
                if ev.data == "[DONE]" {
                    self.end();
                    return None;
                }
                if ev.data.is_empty() {
                    continue;
                }
                if is_error_event(&ev) {
                    self.end();
                    let mut err = ApiError::from_response(0, ev.data, self.meta.headers.clone());
                    err.idempotency_key.clone_from(&self.meta.idempotency_key);
                    return Some(Err(err.into()));
                }
                return Some(match T::from_event(&ev.data) {
                    Ok(item) => Ok(item),
                    Err(source) => {
                        self.end();
                        Err(Error::Decode {
                            request_id: self.meta.request_id.clone(),
                            source,
                            task_id: None,
                            idempotency_key: self.meta.idempotency_key.clone(),
                        })
                    }
                });
            }
            let Some(response) = self.response.as_mut() else {
                self.done = true;
                return None;
            };
            match response.chunk().await {
                Ok(Some(chunk)) => self.parser.push(&chunk),
                Ok(None) => {
                    self.parser.finish();
                    self.response = None;
                }
                Err(e) => {
                    self.end();
                    let key = self.meta.idempotency_key.clone();
                    return Some(Err(connection(false, Some(e), key)));
                }
            }
        }
    }
}

/// A chat completion stream with an accumulator: read chunks with [`next`](Self::next), or join
/// everything with [`final_completion`](Self::final_completion).
#[derive(Debug)]
pub struct ChatCompletionStream {
    inner: Stream<ChatCompletionChunk>,
    usage: Option<ChatUsage>,
    acc: Accumulator,
}

impl ChatCompletionStream {
    pub(crate) fn new(response: reqwest::Response, meta: ResponseMeta) -> ChatCompletionStream {
        ChatCompletionStream {
            inner: Stream::new(response, meta),
            usage: None,
            acc: Accumulator::default(),
        }
    }

    /// The transport facts of the streamed response.
    pub fn meta(&self) -> &ResponseMeta {
        self.inner.meta()
    }

    /// The final usage (tokens and `cost`) once the stream has ended.
    pub fn usage(&self) -> Option<&ChatUsage> {
        self.usage.as_ref()
    }

    /// The next chunk; `None` at the end of the stream.
    pub async fn next(&mut self) -> Option<Result<ChatCompletionChunk>> {
        let item = self.inner.next().await;
        if let Some(Ok(chunk)) = &item {
            if let Some(u) = &chunk.usage {
                self.usage = Some(u.clone());
            }
            self.acc.add(chunk);
        }
        item
    }

    /// Reads the rest of the stream and joins everything read into one [`ChatCompletion`].
    pub async fn final_completion(mut self) -> Result<ChatCompletion> {
        while let Some(item) = self.next().await {
            item?;
        }
        let meta = self.inner.meta.clone();
        self.acc.result(self.usage.take(), meta)
    }
}

#[derive(Debug, Default)]
struct ChoiceAcc {
    content: String,
    reasoning: String,
    refusal: String,
    finish: String,
    tools: BTreeMap<i64, ChatToolCall>,
}

#[derive(Debug, Default)]
struct Accumulator {
    head: Option<(String, i64, String)>,
    choices: BTreeMap<i64, ChoiceAcc>,
}

impl Accumulator {
    fn add(&mut self, ch: &ChatCompletionChunk) {
        if self.head.is_none() {
            self.head = Some((ch.id.clone(), ch.created, ch.model.clone()));
        }
        for c in &ch.choices {
            let acc = self.choices.entry(c.index).or_default();
            if let Some(s) = &c.delta.content {
                acc.content.push_str(s);
            }
            if let Some(s) = &c.delta.reasoning_content {
                acc.reasoning.push_str(s);
            }
            if let Some(s) = &c.delta.refusal {
                acc.refusal.push_str(s);
            }
            if let Some(f) = c.finish_reason.as_deref().filter(|f| !f.is_empty()) {
                acc.finish = f.to_string();
            }
            for t in &c.delta.tool_calls {
                let tc = acc.tools.entry(t.index).or_insert_with(|| ChatToolCall {
                    r#type: "function".into(),
                    ..ChatToolCall::default()
                });
                if let Some(id) = t.id.as_deref().filter(|s| !s.is_empty()) {
                    tc.id = id.to_string();
                }
                if let Some(f) = &t.function {
                    tc.function.name.push_str(f.name.as_deref().unwrap_or(""));
                    tc.function
                        .arguments
                        .push_str(f.arguments.as_deref().unwrap_or(""));
                }
            }
        }
    }

    fn result(self, usage: Option<ChatUsage>, meta: ResponseMeta) -> Result<ChatCompletion> {
        let (Some((id, created, model)), Some(usage)) = (self.head, usage) else {
            let mut err = ApiError::local(
                0,
                "the stream ended before its final usage chunk",
                crate::ErrorKind::Other,
            );
            err.idempotency_key = meta.idempotency_key;
            err.unreadable = true;
            return Err(err.into());
        };
        let choices = self
            .choices
            .into_iter()
            .map(|(index, acc)| {
                let has_tools = !acc.tools.is_empty();
                let message = ChatCompletionMessage {
                    role: "assistant".into(),
                    content: (!acc.content.is_empty() || !has_tools).then_some(acc.content),
                    reasoning_content: (!acc.reasoning.is_empty()).then_some(acc.reasoning),
                    refusal: (!acc.refusal.is_empty()).then_some(acc.refusal),
                    tool_calls: acc.tools.into_values().collect(),
                };
                let finish_reason = if acc.finish.is_empty() {
                    "stop".into()
                } else {
                    acc.finish
                };
                ChatCompletionChoice {
                    index,
                    message,
                    finish_reason,
                }
            })
            .collect();
        Ok(ChatCompletion {
            id,
            object: "chat.completion".into(),
            created,
            model,
            choices,
            usage,
            system_fingerprint: None,
            meta,
            raw: bytes::Bytes::new(),
        })
    }
}
