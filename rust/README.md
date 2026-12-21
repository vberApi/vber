# vber.ai Rust SDK

The official Rust client for the [vber.ai API](https://www.vber.ai/docs): chat, embeddings,
images, audio, video and long-running tasks behind one key.

- **Async, on tokio** — one cheap-to-clone `Client` shared across tasks, rustls by default.
- **Safe by default** — retries with backoff that honour `Retry-After`, an `Idempotency-Key` on every
  POST (reused by its retries, so a retry never charges twice), errors you match with `err.is(ErrorKind::…)`,
  and result downloads that never send your key to the CDN.
- **Tasks made simple** — `tasks().run` creates a task, waits with `Prefer: wait`, falls back to
  polling and returns the finished result.
- Typed requests and responses for every documented member, `extra` for anything else, and the raw
  JSON of every response.

```sh
cargo add vber
cargo add tokio --features macros,rt-multi-thread
cargo add serde_json  # the json! macro for model inputs
```

## Quickstart

```rust,no_run
use serde_json::json;
use vber::{ChatCompletionParams, ChatMessage, Client, TaskCreateParams, WaitOptions};

#[tokio::main]
async fn main() -> vber::Result<()> {
    let client = Client::new()?; // reads VBER_API_KEY

    let reply = client
        .chat()
        .completions()
        .create(ChatCompletionParams {
            model: "<chat-model-id>".into(),
            messages: vec![ChatMessage::user("Write a one-line tagline for a documentary about red foxes.")],
            ..Default::default()
        })
        .await?;
    println!("{} {}", reply.choices[0].message.text(), reply.usage.cost);

    let task = client
        .tasks()
        .run(
            TaskCreateParams {
                model: "<video-model-id>".into(),
                input: json!({"prompt": "A red fox running through fresh snow", "duration": 5, "resolution": "720p"}),
                ..Default::default()
            },
            WaitOptions::new(),
        )
        .await?;
    client.tasks().download_to(&task, "fox.mp4").await?;
    println!("{} {}", task.id, task.cost.unwrap_or_default());
    Ok(())
}
```

`<chat-model-id>` and `<video-model-id>` stand for IDs from the model catalogue: `client.models().list(Default::default())` lists them, with their prices.

Streaming, quotes, files, webhooks, errors and every option are in [DOCS.md](https://github.com/vberApi/vber/blob/main/rust/DOCS.md).

Requires Rust 1.85 or newer. TLS is rustls by default; `default-features = false, features = ["native-tls"]` uses the platform's TLS instead.

## License

Apache-2.0
