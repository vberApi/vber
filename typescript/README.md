# vber.ai TypeScript SDK

The official TypeScript / JavaScript client for the [vber.ai API](https://www.vber.ai/docs):
chat, embeddings, images, audio, video and long-running tasks behind one key.

- **Runs everywhere `fetch` does** — Node 18+, Deno, Bun, Cloudflare Workers and other edge
  runtimes. No runtime dependencies.
- **ESM and CommonJS**, full types generated from the OpenAPI contract.
- **Safe by default** — automatic retries with backoff that honour `Retry-After`, an
  `Idempotency-Key` on every POST (reused by its retries, so a retry never charges twice), typed
  errors, and result downloads that never send your key to the CDN.
- **Tasks made simple** — `tasks.run()` creates a task, waits with `Prefer: wait`, falls back to
  polling, and hands you the finished result.

```sh
npm install @vber.ai/sdk
```

## Quickstart

```ts
import Vber from '@vber.ai/sdk';
import { saveTo } from '@vber.ai/sdk/node';

const client = new Vber(); // reads VBER_API_KEY

const reply = await client.chat.completions.create({
  model: '<chat-model-id>',
  messages: [{ role: 'user', content: 'Write a one-line tagline for a documentary about red foxes.' }],
});
console.log(reply.choices[0].message.content, `$${reply.usage.cost}`);

const task = await client.tasks.run({
  model: '<video-model-id>',
  input: { prompt: 'A red fox running through fresh snow', duration: 5, resolution: '720p' },
});
await saveTo(await client.tasks.download(task), 'fox.mp4');
console.log(`${task.id} cost $${task.cost}`);
```

`<chat-model-id>` and `<video-model-id>` stand for IDs from the model catalogue: `await client.models.list()` lists them, with their prices.

Streaming, quotes, files, webhooks, errors and every option are in [DOCS.md](https://github.com/vberApi/vber/blob/main/typescript/DOCS.md).

## Requirements

Node 18 or newer, Deno 2, Bun 1.x, or any runtime with `fetch` and Web Crypto. On Node 18 the
first multipart upload prints a one-time `buffer.File` `ExperimentalWarning` from Node's own
`FormData`; Node 20 and newer do not.

The SDK refuses to run in a web page unless you pass `dangerouslyAllowBrowser: true`: an API key in
browser code is readable by every visitor. The flag lifts only that guard: the API sends no CORS
headers, so a browser cannot call it directly. Keep the key on a server.

## License

Apache-2.0
