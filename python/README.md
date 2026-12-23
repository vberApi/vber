# vber.ai Python SDK

The official Python client for the [vber.ai API](https://www.vber.ai/docs): chat, embeddings,
images, audio, video and long-running tasks behind one key.

- **Sync and asyncio** clients with the same surface (`Vber`, `AsyncVber`), built on `httpx`.
- **Fully typed** (`py.typed`, checked with `mypy --strict`): dataclass models for every response.
- **Safe by default** — retries with backoff that honour `Retry-After`, an `Idempotency-Key` on every
  POST (reused by its retries, so a retry never charges twice), typed errors, and result downloads
  that never send your key to the CDN.
- **Tasks made simple** — `tasks.run()` creates a task, waits with `Prefer: wait`, falls back to
  polling and returns the finished result.

```sh
pip install vber
```

## Quickstart

```python
from vber import Vber

client = Vber()  # reads VBER_API_KEY

reply = client.chat.completions.create(
    model="<chat-model-id>",
    messages=[{"role": "user", "content": "Write a one-line tagline for a documentary about red foxes."}],
)
print(reply.choices[0].message.content, reply.usage.cost)

task = client.tasks.run(
    model="<video-model-id>",
    input={"prompt": "A red fox running through fresh snow", "duration": 5, "resolution": "720p"},
)
client.tasks.download_to(task, "fox.mp4")
print(task.id, task.cost)
```

`<chat-model-id>` and `<video-model-id>` stand for IDs from the model catalogue: `client.models.list()` lists them, with their prices.

Streaming, async, quotes, files, webhooks, errors and every option are in [DOCS.md](https://github.com/vberApi/vber/blob/main/python/DOCS.md).

Requires Python 3.10 or newer.

## License

Apache-2.0
