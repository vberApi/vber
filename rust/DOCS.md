---
title: Rust SDK
description: The official Rust client — async on tokio, typed requests and responses, rustls by default.
sdk: rust
package: vber
version: 0.4.0
install: cargo add vber
order: 6
---

# Rust SDK

The `vber` crate wraps the whole public API, asynchronously on tokio. One `Client` is cheap to clone
and safe to share between tasks: clones share one connection pool. Rust 1.85+. 繁體中文版：[`DOCS.zh-TW.md`](DOCS.zh-TW.md).

## Install

```sh
cargo add vber
cargo add tokio --features macros,rt-multi-thread
cargo add serde_json  # the json! macro for model inputs
```

TLS is rustls by default; `vber = { version = "0.4", default-features = false, features = ["native-tls"] }`
uses the platform's TLS instead.

With Rust 1.85 to 1.87 in a project of edition 2021, put `resolver = "3"` under `[package]` (or
`[workspace]`) in `Cargo.toml` before `cargo add`: Cargo then picks dependency versions your compiler
can build. Edition 2024 does so by default.

The model IDs in the samples are examples; the [models page](https://www.vber.ai/models) lists the ones on sale.

## Configure

```rust
use std::time::Duration;
use vber::Client;

let client = Client::builder()
    .timeout(Duration::from_secs(120))
    .max_retries(3)
    .build()?;
```

| Builder method | Default | Meaning |
|---|---|---|
| `api_key` | `VBER_API_KEY` | Your key (`sk-vb-…`). `anonymous()` reads the public catalogue without one. |
| `base_url` | `VBER_BASE_URL`, then `https://api.vber.ai` | API origin; a trailing `/v1` is accepted. |
| `timeout` | 10 min | Bound of one buffered attempt, reading the body included; streams and downloads run until you drop them. |
| `max_retries` | 2 | Retries after connection errors, timeouts, `429` and `503`; `0` also turns off the wait for a request still running. |
| `max_retry_delay` | 60 s | Longest `Retry-After` waited out automatically; a longer one is returned at once. |
| `header` | — | Extra header on every API request (never sent to result downloads). |
| `http_client` | `vber::reqwest::ClientBuilder::new()` | Your own reqwest settings (proxies, TLS roots, pool). The SDK follows redirects itself. |
| `webhook_secret(s)` | `VBER_WEBHOOK_SECRET` | Secret(s) for `client.webhooks()`. |

`vber::reqwest` is the reqwest the SDK is built on: `http_client` and `webhooks().verify_headers` take
its types, so they need no `reqwest` dependency of your own.

```rust
let client = Client::builder()
    .http_client(vber::reqwest::Client::builder().connect_timeout(Duration::from_secs(5)))
    .build()?;
```

`Client::new()` is `Client::builder().build()`. Per-call options go through `with_options` on any
resource: `RequestOptions::new()` with `idempotency_key`, `timeout`, `max_retries`, `header` and
`wait` (task and video creation).

```rust
let tasks = client.tasks().with_options(RequestOptions::new().wait(Duration::from_secs(30)));
```

Request structs have a typed field for every documented member and `extra` for anything else (model
parameters from the model's `input_schema`, for example); fill the rest with `..Default::default()`.
Response structs are `#[non_exhaustive]`: read their fields, and new API fields arrive without a
breaking change.

## Chat

```rust
use vber::{ChatCompletionParams, ChatMessage};

let out = client
    .chat()
    .completions()
    .create(ChatCompletionParams {
        model: "seed-2-1-turbo".into(),
        messages: vec![
            ChatMessage::system("You are a concise copywriter."),
            ChatMessage::user("Write a one-line tagline for a documentary about red foxes."),
        ],
        temperature: Some(0.7),
        ..Default::default()
    })
    .await?;
out.choices[0].message.text();
out.usage.cost; // "0.0001" — the final charge, 4 decimals
```

A stream yields chunks with `next().await`. The final chunk carries the usage and the charge, and
`final_completion()` joins everything read into one completion:

```rust
let mut stream = client.chat().completions().create_stream(params).await?;
while let Some(chunk) = stream.next().await {
    let chunk = chunk?; // an ApiError when the stream ended with an error event
    if let Some(text) = chunk.choices.first().and_then(|c| c.delta.content.as_deref()) {
        print!("{text}");
    }
}
if let Some(usage) = stream.usage() {
    println!("{}", usage.cost);
}
```

Dropping the stream closes the connection and cancels the request; the tokens produced so far are
charged.

### Tools

Pass function definitions in `tools`. When the model calls them, `message.tool_calls` carries each
call's `id`, `function.name` and `function.arguments` (JSON text). Send the assistant message back as
it came (`.into()` turns it into a `ChatMessage`), then one `ChatMessage::tool` per call with your
result, and ask again:

```rust
use serde_json::json;
use vber::{ChatCompletionParams, ChatMessage};

let tools = vec![json!({
    "type": "function",
    "function": {
        "name": "get_weather",
        "description": "The current weather of a city",
        "parameters": {
            "type": "object",
            "properties": {"city": {"type": "string"}},
            "required": ["city"]
        }
    }
})];
let mut messages = vec![ChatMessage::user("What is the weather in Oslo?")];
loop {
    let out = client
        .chat()
        .completions()
        .create(ChatCompletionParams {
            model: "seed-2-1-turbo".into(),
            messages: messages.clone(),
            tools: tools.clone(),
            ..Default::default()
        })
        .await?;
    let reply = out.choices[0].message.clone();
    if reply.tool_calls.is_empty() {
        println!("{}", reply.text());
        break;
    }
    let calls = reply.tool_calls.clone();
    messages.push(reply.into()); // the assistant turn, its tool calls included
    for call in calls {
        let result = run_tool(&call.function.name, &call.function.arguments); // your code
        messages.push(ChatMessage::tool(call.id, result));
    }
}
```

`tool_choice` and `parallel_tool_calls` steer the calls. In a stream, tool calls arrive in pieces in
`delta.tool_calls`; `final_completion()` joins them into `message.tool_calls`.

### Files in messages

`chat_inputs` of the model detail lists the kinds of file a model reads in its messages: `image`, `audio`,
`video`, `document`. Without it the model reads text only.

```rust
let review = client
    .chat()
    .completions()
    .create(ChatCompletionParams {
        model: model.into(),
        messages: vec![ChatMessage::user(json!([
            {"type": "file", "file": {"file_id": file.id}, "cache_control": {"type": "ephemeral"}},
            {"type": "video_url", "video_url": {"url": "https://example.com/demo.mp4"}},
            {"type": "text", "text": "Does the video follow the brief?"},
        ]))],
        ..Default::default()
    })
    .await?;
```

A `file` part takes the `file_id` of an [upload](#files), or `file_data` with a `data:` URI or an HTTPS
URL. `messages` carries documents as `document` blocks and `responses` as `input_file` parts. How many
files a request holds and how large they may be is in `x-chat-files` of `messages` in the model's
`input_schema`; a file outside those limits fails with `input_unprocessable`. `cache_control` caches
the prompt up to and including that part, on models that support it; other models ignore it.
`usage.prompt_tokens_details` has the tokens billed apart: `cached_tokens`, `cache_write_tokens`,
`audio_tokens` and `cached_audio_tokens`.

## Quotes

Every generating resource has `quote`: the request is validated and priced (`dry_run`), nothing runs
and nothing is charged.

```rust
let q = client
    .tasks()
    .quote(TaskCreateParams { model: "seedance-2-5".into(), input: input.clone(), ..Default::default() })
    .await?;
q.cost_estimate; // "1.4071": a conservative estimate, not a cap
q.charge_basis;  // "actual_usage": the charge is the price of what the model actually used
```

Available on `chat().completions()`, `embeddings()`, `images()`, `audio().speech()`, `tasks()`,
`videos()`, `messages()` and `responses()`. The quote is not a cap: the final charge follows the
actual usage (tokens, images, output seconds …), usually below the quote, and above it when the model used more than estimated, whether or not the call carries `max_cost_estimate`.

## Estimate limit

Every billable params struct has `max_cost_estimate`, a limit on the cost estimate of the call in
USD (a string with at most 4 decimals; `None` means no limit). A request whose estimate is above it
fails with `ErrorKind::MaxCostEstimateExceeded` (402, also `ErrorKind::Billing`) before any work; a
chat sent without `max_tokens` has its output limit lowered to what it affords (it may end
with finish reason `length`). It checks the estimate only: the charge follows the actual usage and
can be above it. Set it on every call an agent or a batch job makes, so a call whose estimate is
higher than expected does not start.

```rust
let params = TaskCreateParams {
    model: "seedance-2-5".into(),
    input: input.clone(),
    max_cost_estimate: Some("1.5000".into()),
    ..Default::default()
};
match client.tasks().run(params, WaitOptions::new()).await {
    Ok(task) => println!("{} {:?}", task.id, task.cost),
    Err(err) if err.is(ErrorKind::MaxCostEstimateExceeded) => {} // nothing ran, nothing was charged
    Err(err) => return Err(err),
}
```

`quote` with `max_cost_estimate` returns the quote of the request sent with it (`q.max_cost_estimate`), or the same error when
the estimate is above it.

## Video and other long-running tasks

`tasks().run` creates the task with `Prefer: wait` (tasks that finish within a minute come back in
the same call), polls with a growing interval otherwise, and returns the succeeded task:

```rust
use serde_json::json;
use vber::{Error, TaskCreateParams, WaitOptions};

let params = TaskCreateParams {
    model: "seedance-2-5".into(),
    input: json!({"prompt": "A red fox running through snow", "duration": 5, "resolution": "720p"}),
    ..Default::default()
};
match client.tasks().run(params, WaitOptions::new().max_wait(Duration::from_secs(600))).await {
    Ok(task) => println!("{:?}", task.output_urls()), // every result URL, main artefact first
    Err(Error::TaskFailed(task)) => {
        // task.cost is "0.0000" when refunded
        let code = task.error.as_ref().map(|e| e.code.as_str()).unwrap_or_default();
        eprintln!("task {} {}: {code}", task.id, task.status);
    }
    Err(Error::WaitTimeout(task)) => eprintln!("still {}", task.status),
    Err(err) => return Err(err),
}
```

A failed poll does not end the wait. When the connection drops, a poll times out, or the API answers
`408`, `429` or any 5xx, the SDK keeps polling (after `Retry-After` when sent, at most 30 s) until
`max_wait`, or until 5 minutes have passed without a good answer; then it returns the error of the last
poll. A poll that stalls is cut at that point too (after 10 seconds at the earliest). Any other answer (`401`, `404` …) ends the wait at once, and so does a `429` whose limit is `0`.

Every error returned once the task exists names it, in its message and in `err.task_id()` (`None` on
other errors). The task carries on and is charged for what it produces: wait for it again instead of
running, and paying for, a second one:

```rust
match client.tasks().run(params, WaitOptions::new()).await {
    Ok(task) => println!("{:?}", task.output_urls()),
    Err(Error::TaskFailed(task)) => eprintln!("task {} {}", task.id, task.status),
    Err(err) => {
        let Some(id) = err.task_id() else { return Err(err) };
        eprintln!("{err}"); // names the task
        client.tasks().wait(id, WaitOptions::new()).await?; // the same task, not a second one
    }
}
```

The building blocks are available on their own:

```rust
let created = client
    .tasks()
    .with_options(RequestOptions::new().wait(Duration::from_secs(30)))
    .create(params.clone())
    .await?;
let done = client.tasks().wait(&created.id, WaitOptions::new().poll_interval(Duration::from_secs(2))).await?;
client.tasks().cancel(&created.id).await?;
let one = client.tasks().get(&created.id).await?;
```

Download results without handing your key to the CDN:

```rust
let n = client.tasks().download_to(&task, "fox.mp4").await?; // streams to disk
let mut file = client.tasks().download(&task, 1).await?;    // any result, chunk by chunk
while let Some(bytes) = file.chunk().await? {
    sink.extend_from_slice(&bytes);
}
```

Result files expire at `task.expires_at` (7 days by default).

A failed download is an `Error::Api` classified by its HTTP status (`ErrorKind::NotFound`,
`ErrorKind::PermissionDenied` …). Its message names only the host, never the storage's response:
`could not download the file: HTTP 403 from <host>`. A download or stream cut off midway is an
`Error::Connection` and is not retried. `download_to` and `save` write a temporary file beside the target
and rename it once complete, so a cut download leaves no partial file and an existing file as it was. A target in a directory where no file can be created, but
that can itself be written, is written in place, and a cut download then leaves it partial.

### Results with several files

A 3D model, a layered image or a video with its last frame comes as several files: the result, other
formats, textures, a material, previews. `output_files()` lists each of them once, the result first, with what
it is; `download_all` saves them all:

```rust
for f in task.output_files() {
    println!("{} {:?} {:?} {:?}", f.filename, f.r#type, f.role, f.format); // role None: the result itself
}
match client.tasks().download_all(&task, "out").await {
    Ok(saved) => println!("{} files in out/{}", saved.len(), task.id),
    Err(vber::Error::Download(e)) => println!("{} saved, {} missing: call it again", e.saved.len(), e.failed.len()),
    Err(e) => return Err(e.into()),
}
```

- Choose by `role`, `format` and `name`, not by position. A role this version does not know is passed on
  as it is.
- Files that refer to each other by name (an OBJ, its MTL and textures; a glTF and its `.bin`) keep the names the
  API gives them, spaces and other letters included, in one directory, so they still find each other. Other files are named after their role, name and
  place: `texture-base-color-1.png`. No two share a name.
- `size` is in bytes and `content_type` says what the bytes are: a texture keeps its name, such as `wood.png`, also
  when it holds a JPEG.
- A file already in the directory is kept. When some files fail, the others are still saved and `download_all`
  returns `Error::Download` with both lists; the next call fetches only the missing ones.
- An expired link is renewed by reading the task again. Once `output_expired` is true the files are gone.
- A video result lists the video first, stills such as the last frame last; `output_urls()` has the same
  order.

## Queue and cancellation

Your account has a concurrency limit per model category (`text`, `image`, `video`, `audio`,
`3d`, `embedding`), and some models have a limit of their own; every request to a model counts in exactly
one pool. A task over its pool's limit is not refused: it is accepted as `queued` with a queue
position, `queue_position` (1 = next to start), and starts in creation order as slots free. Its price
is fixed and its amount authorized when it is created; while it waits it holds no slot. `on_update`
sees every state the SDK polls:

```rust
let waits = WaitOptions::new().max_wait(Duration::from_secs(1800)).on_update(|t: &Task| {
    match (&t.status, t.queue_position) {
        (TaskStatus::Queued, Some(position)) => println!("queued, position {position}"),
        (status, _) => println!("{status}"),
    }
});
let task = client.tasks().run(params, waits).await?;
```

Only a task that is still `queued` can be canceled: it is free and the authorized amount is released
in full. Once the task has started (`processing`), canceling fails with
`ErrorKind::TaskNotCancellable` (409 `task_not_cancellable`) and the task is not affected; it is
charged only for what it produces. A running task can return to `queued` (its place kept) and is then
cancelable again, free. A canceled task carries its `cost`: free when it was canceled while queued,
possibly charged when support stopped it after it started:

```rust
if created.status.is_cancellable() {
    match client.tasks().cancel(&created.id).await {
        Ok(canceled) => println!("{} {:?}", canceled.status, canceled.cost), // canceled Some("0.0000")
        Err(err) if err.is(ErrorKind::TaskNotCancellable) => {}            // it started in the meantime
        Err(err) => return Err(err),
    }
}
```

- `queue_position` is a place in your own queue, not a time estimate; `queued_at` and `started_at`
  tell when the task began waiting and when it started.
- A full queue refuses the create with `ErrorKind::QueueFull` (429 `queue_full`): nothing is created
  or charged, and `details` (`category`, `model`, `queued`, `queue_limit`) names the pool. A task
  that waits longer than the maximum queue time fails with `queue_timeout` and is not charged.
- `max_wait` bounds only your wait: after it, `Error::WaitTimeout` carries the last state and the
  task carries on, queued or running.
- Synchronous requests never queue: over the limit they are refused with `ErrorKind::RateLimit`
  (`concurrency_limit_exceeded`). Their responses report the pool in `meta().concurrency`: `limit` is
  the pool's limit, `remaining` how many more requests you can start now — the pool's free slots, or
  fewer when your API key's own concurrency limit leaves fewer. A refusal by the key's own limit names
  no pool (`details` has the key's `limit` and `in_use`, no `category`) and sends no
  `X-Concurrency-*` headers. Synchronous requests share the pool with your tasks, so heavy
  synchronous traffic delays the queued tasks of the same pool.
- `account().get()` lists each pool's limit with what is in use and queued. A model listed in
  `concurrency.models` has a pool of its own; every other model counts in its category's pool.

## Lists and pagination

```rust
let page = client
    .tasks()
    .list(&TaskListParams { status: Some(TaskStatus::Succeeded), limit: Some(50), ..Default::default() })
    .await?;

let mut all = client.tasks().list_all(TaskListParams { limit: Some(100), ..Default::default() });
while let Some(task) = all.next().await {
    let task = task?;
    println!("{} {}", task.id, task.status);
}
```

`videos().list_all` and `files().list_all` page the same way.

## Images, embeddings, audio

```rust
let images = client
    .images()
    .generate(ImageGenerateParams {
        model: "seedream-5-5".into(),
        prompt: "A red fox in fresh snow".into(),
        size: Some("1024x1024".into()),
        ..Default::default()
    })
    .await?;
images.data[0].url.as_deref();

let edited = client
    .images()
    .edit(ImageEditParams {
        model: model.into(),
        prompt: "Snowy pine forest background".into(),
        image_files: vec![FileData::from_path("fox.png").await?], // or image: URLs
        ..Default::default()
    })
    .await?;

let vectors = client
    .embeddings()
    .create(EmbeddingParams { model: model.into(), input: json!(["red fox", "arctic fox"]), ..Default::default() })
    .await?;
let v: Vec<f64> = vectors.vector(0)?;

let speech = client
    .audio()
    .speech()
    .create(SpeechParams { model: model.into(), input: "Red foxes hunt by sound.".into(), voice: voice.into(), ..Default::default() })
    .await?;
speech.meta().cost.as_deref(); // charge from X-Cost
speech.save("fox.mp3").await?;

let text = client
    .audio()
    .transcriptions()
    .create(TranscriptionParams { model: model.into(), file: FileData::from_path("clip.mp3").await?, ..Default::default() })
    .await?;
```

A model that returns more than its result says what each file is: the base and the layers of a
layered image carry `role` (`base`, `layer`), `index` (a layer's place in the stack, `0` at the
bottom), `name`, `description` and `box` (`[left, top, right, bottom]` in pixels on the base) on each
image, and a task lists every file it produced in `output.outputs` with the same fields. Pick files
by `role`, not by position; the fields are optional. The Images guide in the
[documentation](https://www.vber.ai/docs) has an example.

## Files

Upload an image, audio, video, 3D or document file once and pass the returned URL to any URL parameter. The SDK
registers the file with its SHA-256, uploads the bytes to the pre-signed URL (without your key) and
waits until the file is `ready`:

```rust
let data = std::fs::read("first-frame.png")?;
let file = client.files().upload("first-frame.png", "image/png", data).await?;
let task = client
    .tasks()
    .run(
        TaskCreateParams {
            model: "seedance-2-5".into(),
            input: json!({"prompt": prompt, "image_url": file.url}),
            ..Default::default()
        },
        WaitOptions::new(),
    )
    .await?;
```

A failed upload to storage is likewise classified by its HTTP status, with the host alone in its
message: `could not upload the file: HTTP 403 to <host>`.

A URL parameter also takes the address of a file you host. It is read when the request runs, so it must
stay publicly reachable, without a sign-in, until the request has finished; a task can wait in the
queue first. A file that cannot be read, or that the model does not take, fails with
`InputUnprocessable` and the reason in its message; a task that was already created fails with the code
`input_unprocessable`. An uploaded file avoids both: it stays readable until it expires, and its type and
size are checked before you use it. The types and size a parameter takes are in its `x-file` in the
model's `input_schema`. The Files guide in the
[documentation](https://www.vber.ai/docs) has the size limits.

## Asset library

Files uploaded with `purpose: "library"` (`files().upload_with` and `FileUploadOptions::library()`) stay in
the account's asset library until you delete them (one-off inputs expire after a day). The library is
deduplicated by SHA-256: uploading bytes it already holds returns the existing file and sends nothing. A
library file is usable as an input by its id (`file_…`) wherever a URL is accepted. `list` and `list_all`
filter by folder, type, tag and name; `update` renames, moves and re-tags; `delete` frees the space;
`download_content` fetches the bytes; `usage` reports the quota (`bytes_used` of `bytes_limit`) with the
folders.

**The library is opened once.** Nothing can be added to the asset library before the account has
opened it: in the console under Library, or with `client.files().enable().await?`. Opening is free and done once per
account, and the platform may require the account to have paid a total amount first (`min_paid`;
`"0.0000"` means there is no condition). `usage` says where the account stands: `enabled`, and
while the library is not open `min_paid`, `paid` and `eligible` (whether opening it would succeed now).
Before that amount is reached, opening fails with an error of kind `ErrorKind::BadRequest` (`invalid_parameter`) whose message
names both amounts, and a library upload fails with `invalid_parameter` on `purpose`. `upload` and `upload_with`
never open the library for you.

```rust
let library = client.files().usage().await?;
if !library.enabled {
    if library.eligible {
        client.files().enable().await?; // once per account, free
    } else {
        println!("opens at {} paid in total; {} so far", library.min_paid, library.paid);
    }
}
```

```rust
let data = std::fs::read("fox.png")?;
let options = FileUploadOptions::library().folder("characters/fox").tags(["reference"]);
let file = client.files().upload_with("fox.png", "image/png", data, options).await?;

let task = client
    .tasks()
    .run(
        TaskCreateParams {
            model: "seedance-2-5".into(),
            input: json!({"prompt": prompt, "image_url": file.id}),
            ..Default::default()
        },
        WaitOptions::new(),
    )
    .await?;

let mut files = client
    .files()
    .list_all(FileListParams { folder: Some("characters/fox".into()), ..Default::default() });
while let Some(file) = files.next().await {
    let file = file?;
    println!("{} {} {:?}", file.id, file.filename, file.tags);
}

let usage = client.files().usage().await?;
println!("{} of {} bytes in {} files", usage.bytes_used, usage.bytes_limit, usage.files);
```

`expires_at` is `None` for a library file. In `FileListParams`, `folder: Some("".into())` is the top level
and `None` every folder.

## Account and models

```rust
let acct = client.account().get().await?;
acct.available;              // what can be authorized right now
acct.concurrency.categories; // per category: limit (None: unlimited), in_use, queued, next_tier
acct.concurrency.models;     // models with a pool of their own

let models = client.models().list(ModelListParams { modality: Some("video".into()), ..Default::default() }).await?;
let detail = client.models().get("seedance-2-5", None).await?; // input_schema, output_schema, pricing
```

A model being retired has `status` `"deprecated"` and keeps working. `retires_at` (Unix seconds; `None` when no
end time is set) is when it stops: from then on it leaves the list and calls to it fail with
`model_retired` for 90 days, then with `model_not_found`. `replacement` is the ID of the model to move to, when one is named.

A model with `status` `"preview"` is one your account may call before it is on sale: it is never in the list, only
its detail has that status, and its parameters and prices may still change. To an account that may
not call it the name does not exist (`model_not_found`).

## Compatibility surfaces

OpenAI Videos, Anthropic Messages and OpenAI Responses are available too, for code that already speaks them:

```rust
let video = client
    .videos()
    .with_options(RequestOptions::new().wait(Duration::from_secs(30)))
    .create(VideoCreateParams {
        model: "seedance-2-5".into(),
        prompt: Some(prompt.into()),
        seconds: Some("5".into()),
        size: Some("1280x720".into()),
        ..Default::default()
    })
    .await?;
let mp4 = client.videos().download_content(&video.id, None).await?; // or Some("thumbnail")

let msg = client
    .messages()
    .create(MessageParams { model: model.into(), max_tokens: 1024, messages: messages.clone(), ..Default::default() })
    .await?;
msg.text();
let mut events = client.messages().create_stream(message_params).await?; // StreamEvent: r#type + data JSON

let resp = client
    .responses()
    .create(ResponseParams { model: model.into(), input: json!("Write a tagline."), ..Default::default() })
    .await?;
resp.output_text();
```

## Errors

Every call returns `vber::Result<T>`. API errors are `Error::Api` with an `ApiError` (`status`,
`error_type`, `code`, `message`, `param`, `request_id`, `retry_after`, `details`, `headers`); match
the class with `err.is(ErrorKind::…)`:

| `ErrorKind` | HTTP | Codes |
|---|---|---|
| `BadRequest` | 400 | `invalid_parameter`, `missing_parameter`, `unsupported_parameter`, `invalid_json` |
| `Authentication` | 401 | `invalid_api_key`, `revoked_api_key` |
| `Billing` | 402 | `insufficient_balance`, `spend_limit_exceeded`, `account_restricted` |
| `MaxCostEstimateExceeded` | 402 | `max_cost_estimate_exceeded` |
| `PermissionDenied` | 403 | `account_suspended`, `ip_not_allowed`, `scope_not_allowed` |
| `NotFound` | 404 | `model_not_found`, `resource_not_found` |
| `ModelRetired` | 404 | `model_retired` |
| `Conflict` | 409 | `request_in_progress` |
| `TaskNotCancellable` | 409 | `task_not_cancellable` |
| `IdempotencyKeyReused` | 422 | `idempotency_key_reused` |
| `ContentRejected` | 422 | `content_rejected` |
| `InputUnprocessable` | 422 | `input_unprocessable` |
| `RateLimit` | 429 | `concurrency_limit_exceeded`, `rate_limit_exceeded`, `rejection_rate_exceeded` |
| `QueueFull` | 429 | `queue_full` |
| `Internal` | 500 | `internal_error` |
| `GenerationFailed` | 502 | `generation_failed` |
| `ServiceUnavailable` | 503 | `service_unavailable` |
| `GatewayTimeout` | 504 | `timeout` |

`MaxCostEstimateExceeded` also matches `Billing`, the 422 classes `Unprocessable`, the 5xx classes `Server`.
Transport failures are `Error::Connection` (`err.is_connection()`, and `err.is_timeout()` for
timeouts).

`TaskNotCancellable` also matches `Conflict` and `QueueFull` also matches `RateLimit`.
`queue_timeout` is never returned by a call: it is the `error.code` of the task in the
`Error::TaskFailed` of a task that waited longer than the maximum queue time (not charged).

```rust
match client.tasks().create(params).await {
    Ok(task) => println!("{}", task.id),
    Err(err) => match err.api() {
        Some(e) if e.is(ErrorKind::QueueFull) => {
            let queued = e.details.as_ref().and_then(|d| d.queued).unwrap_or_default();
            eprintln!("{queued} tasks already queued; retry in {:?} or cancel some", e.retry_after);
        }
        Some(e) if e.is(ErrorKind::Billing) => {} // top up
        Some(e) => eprintln!("{} {} {:?}", e.code, e.message, e.request_id), // quote the request id to support
        None => return Err(err),
    },
}
```

A model that was on sale and was retired within the last 90 days answers `model_retired` instead of
`model_not_found`. `ModelRetired` also matches `NotFound`, so a handler for a missing model still catches it; it is
never retried and nothing is charged. `details.retired_at` is when the model was retired (Unix seconds) and `details.replacement`
the ID of the model to use instead: `None` when none is named or it is no longer on sale. After 90 days the ID
answers `model_not_found` like any unknown name. A replacement can take different input and has its own
price: read its model detail before switching.

```rust
if let Err(err) = client.tasks().create(params).await {
    match err.api() {
        Some(e) if e.is(ErrorKind::ModelRetired) => {
            // retired_at is Unix seconds; replacement is None when no model is named
            let d = e.details.clone().unwrap_or_default();
            eprintln!("retired at {:?}; switch to {:?}", d.retired_at, d.replacement);
        }
        _ => return Err(err),
    }
}
```

`message` may be a sanitised explanation from the model backend: treat it as untrusted text.

## Retries, timeouts and idempotency

- Connection errors and timeouts (while the response body is read too),
  `429` and `503` are retried with exponential backoff (0.5 s, 1 s, 2 s … with jitter), waiting
  exactly `Retry-After` when sent. A `Retry-After`
  longer than `max_retry_delay` is returned at once. Never retried: `409 task_not_cancellable`, and
  a `429 concurrency_limit_exceeded` whose `details.limit` is `0` (the model is not available to your
  account, or your API key's own concurrency limit is 0).
- Every POST carries an `Idempotency-Key` (`sdk-<uuid>`), the same on every retry: the API replays the
  first result instead of running and charging twice. `RequestOptions::idempotency_key` makes a
  request safe to repeat across processes (keys are kept for 24 hours).
- A `409 request_in_progress` means an earlier attempt of the same call is still running. It does
  not count as a retry: the call is repeated under the same key for up to 10 minutes (`max_retries`
  0 turns this off), so you get the first result instead of an error. Every error of a POST carries
  the key it was sent under in `idempotency_key()`: to try again, repeat the same call with that
  key. A new key could run and charge it twice.
  That holds after a `200` as well: a stream that fails or breaks off, and an answer that cannot be
  read, carry the key too.
- `RequestOptions::wait` and `tasks().run` raise the timeout of that attempt to the wait plus 15 s when
  it is shorter, the `timeout` of your own `http_client` settings included. A `read_timeout` set there
  cannot be raised: keep it at 75 s or more, the longest a `Prefer: wait` call takes.
- Dropping a call's future cancels it at once, retries, waits and polling included:
  `tokio::time::timeout` bounds a whole call.

## Webhooks

Verify every delivery over the **raw** body before trusting it. With axum:

```rust
use axum::{body::Bytes, extract::State, http::StatusCode};
use vber::reqwest::header::HeaderMap; // the http crate's HeaderMap, the one axum uses

async fn hook(State(client): State<vber::Client>, headers: HeaderMap, body: Bytes) -> StatusCode {
    let Ok(event) = client.webhooks().verify_headers(&body, &headers, Default::default()) else {
        return StatusCode::BAD_REQUEST; // Error::WebhookVerification
    };
    if event.r#type == "task.succeeded" {
        if let Ok(task) = event.task() { // the full task snapshot
            deliver(task);
        }
    }
    StatusCode::NO_CONTENT
}
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`; during a secret
  rotation the header carries one `v1` per active secret, and several secrets may be configured.
- Signatures older than `VerifyOptions::tolerance` (default 5 minutes) are refused, against replays.
- Delivery is at least once and unordered: de-duplicate on `event.id` (the `X-Event-Id` header).
- `vber::sign_webhook(body, secret, unix_seconds)` produces a header for testing your own handler.

## Money

Money is a USD decimal string, never a float. Amounts (`cost`, `cost_estimate`, `balance`,
`available`, `min_charge`, limits) have exactly four places (`"1.3955"`); catalogue unit prices
(`PriceItem::price`) have 4 to 9 (`"0.2790924"`) and are never rounded: a charge sums quantity × unit
price and rounds up once to $0.0001. The helpers parse both exactly:

```rust
use vber::{format_usd, to_nano_usd};

let mut total: i64 = 0;
for task in &page.data {
    if let Some(cost) = &task.cost {
        total += to_nano_usd(cost)?;
    }
}
format_usd(total); // "12.4310"

let per_second = to_nano_usd("0.2790924")?;
format_usd(30 * per_second); // "8.3728": 30 s, rounded up once
```

A price line with `increment` is charged by the started unit: the quantity is rounded up to a multiple of it before the
price applies (`"1"` on `output_second`: every started second). A line with an `output.` condition is charged
per returned file, each rounded by itself. `quote()` does this arithmetic for you.

## Response metadata and raw JSON

Every response has `meta()` (`request_id`, `cost` from `X-Cost`, `rate_limit`, `concurrency` — from
`X-Concurrency-*` on a synchronous generation response: the `limit` of the pool it counted in and
`remaining`, how many more requests you can start now (the pool's free slots, or fewer when your API
key's own concurrency limit leaves fewer); `None` when the pool is unlimited — `idempotency_key`,
`headers`) and `raw_json()`, the body exactly as received — fields added to the API after this SDK
version included.
