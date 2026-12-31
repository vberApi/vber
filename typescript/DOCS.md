---
title: TypeScript SDK
description: The official TypeScript and JavaScript client — Node 18+, Deno, Bun and edge runtimes.
sdk: typescript
package: '@vber.ai/sdk'
version: 0.4.0
install: npm install @vber.ai/sdk
order: 1
---

# TypeScript SDK

`@vber.ai/sdk` wraps the whole public API in a typed client with no runtime dependencies. It uses
only `fetch`, Web Crypto and web streams, so the same package runs on Node 18+, Deno 2, Bun and
edge runtimes, as ES modules or CommonJS. 繁體中文版：[`DOCS.zh-TW.md`](DOCS.zh-TW.md).

## Install

```sh
npm install @vber.ai/sdk      # pnpm add / yarn add / bun add work the same
```

```ts
import Vber from '@vber.ai/sdk';          // ESM
const { Vber } = require('@vber.ai/sdk'); // CommonJS
```

The model IDs in the samples are examples; the [models page](https://www.vber.ai/models) lists the ones on sale.

## Configure

```ts
const client = new Vber({
  apiKey: process.env.VBER_API_KEY, // the default
  timeout: 120_000,                    // ms per attempt (default 10 min)
  maxRetries: 3,                       // default 2
});
```

| Option | Default | Meaning |
|---|---|---|
| `apiKey` | `VBER_API_KEY` | Your key (`sk-vb-…`). Pass `null` to read the public catalogue anonymously. |
| `baseURL` | `VBER_BASE_URL`, then `https://api.vber.ai` | API origin; a trailing `/v1` is accepted. |
| `timeout` | `600000` | Milliseconds one attempt may take, its response body included. |
| `maxRetries` | `2` | Retries after connection errors, timeouts, `429` and `503`; `0` also turns off the wait for a request still running. |
| `maxRetryDelay` | `60000` | Longest `Retry-After` waited out automatically; a longer one is thrown at once. |
| `defaultHeaders` | — | Extra headers on every API request (never sent to result downloads). |
| `fetch` | global `fetch` | A custom implementation (proxies, instrumentation, tests). |
| `webhookSecret` | `VBER_WEBHOOK_SECRET` | Secret(s) for `client.webhooks.verify()`. |
| `dangerouslyAllowBrowser` | `false` | Lift the SDK's refusal to run in a web page. It lifts only that guard: the API sends no CORS headers, so a browser cannot call it directly. Keep the key on your server. |

Every method also takes per-call options: `{ idempotencyKey, timeout, maxRetries, headers, signal }`.

## Chat

```ts
const completion = await client.chat.completions.create({
  model: 'seed-2-1-turbo',
  messages: [
    { role: 'system', content: 'You are a concise copywriter.' },
    { role: 'user', content: 'Write a one-line tagline for a documentary about red foxes.' },
  ],
});
completion.choices[0].message.content;
completion.usage.cost; // "0.0001" — the final charge, 4 decimals
```

Stream with `stream()` (or `create({ stream: true })`) and iterate with `for await`. The final chunk
carries the usage and the charge; `finalCompletion()` joins everything into one completion.

```ts
const stream = await client.chat.completions.stream({ model: 'seed-2-1-turbo', messages });
for await (const chunk of stream) {
  process.stdout.write(chunk.choices[0]?.delta.content ?? '');
}
console.log(stream.usage?.cost);

const joined = await (await client.chat.completions.stream({ model, messages })).finalCompletion();
```

Abort a stream with `stream.controller.abort()` (or pass `signal`); the request is canceled and the
tokens produced so far are charged. The loop then throws the signal's `AbortError` (its `reason`), not
a `VberError`; any call aborted through `signal` does the same. An error after output started is
thrown from the loop as a typed error; a connection lost mid-way is an `APIConnectionError`, and the
stream is not retried.

Model parameters that are not part of the OpenAI shape go straight into the body — they come from the
model's `input_schema` (`client.models.retrieve(id)`).

### Files in messages

`chat_inputs` of the model detail lists the kinds of file a model reads in its messages: `image`, `audio`,
`video`, `document`. Without it the model reads text only.

```ts
const review = await client.chat.completions.create({
  model,
  messages: [
    {
      role: 'user',
      content: [
        { type: 'file', file: { file_id: file.id }, cache_control: { type: 'ephemeral' } },
        { type: 'video_url', video_url: { url: 'https://example.com/demo.mp4' } },
        { type: 'text', text: 'Does the video follow the brief?' },
      ],
    },
  ],
});
```

A `file` part takes the `file_id` of an [upload](#files), or `file_data` with a `data:` URI or an HTTPS
URL. `messages` carries documents as `document` blocks and `responses` as `input_file` parts. How many
files a request holds and how large they may be is in `x-chat-files` of `messages` in the model's
`input_schema`; a file outside those limits fails with `input_unprocessable`. `cache_control` caches
the prompt up to and including that part, on models that support it; other models ignore it.
`usage.prompt_tokens_details` has the tokens billed apart: `cached_tokens`, `cache_write_tokens`,
`audio_tokens` and `cached_audio_tokens`.

## Quotes

Every generating resource has `quote()`: the request is validated and priced (`dry_run`) but nothing
runs and nothing is charged.

```ts
const quote = await client.tasks.quote({ model: 'seedance-2-5', input: { prompt, duration: 5 } });
quote.cost_estimate; // "1.4071": a conservative estimate, not a cap
quote.charge_basis; // "actual_usage": the charge is the price of what the model actually used
```

Available on `chat.completions`, `embeddings`, `images`, `audio.speech`, `tasks`, `videos`,
`messages` and `responses`. The quote is not a cap: the final charge follows the actual usage
(tokens, images, output seconds …), usually below the quote, and above it when the model used more than estimated, whether or not the call carries `max_cost_estimate`.

## Estimate limit

Every billable call takes `max_cost_estimate`, a limit on its cost estimate in USD (a string with at
most 4 decimals). A request whose estimate is above it fails with `MaxCostEstimateExceededError`
(402) before any work; a chat sent without `max_tokens` has its output limit lowered to what it affords (it may end with finish reason `length`). It checks the estimate only: the charge
follows the actual usage and can be above it. Set it on every call an agent or a batch job makes, so
a call whose estimate is higher than expected does not start.

```ts
import { MaxCostEstimateExceededError } from '@vber.ai/sdk';

try {
  const task = await client.tasks.run({ model: 'seedance-2-5', input: { prompt, duration: 10 }, max_cost_estimate: '3.0000' });
} catch (e) {
  if (e instanceof MaxCostEstimateExceededError) console.log(e.message); // nothing ran, nothing was charged
  else throw e;
}
```

`quote()` with `max_cost_estimate` returns the quote of the request sent with it (`quote.max_cost_estimate`), or the same
error when the estimate is above it.

## Video and other long-running tasks

`tasks.run()` creates the task with `Prefer: wait` (tasks that finish within a minute come back in the
same call), polls with a growing interval otherwise, and resolves with the succeeded task:

```ts
const task = await client.tasks.run(
  { model: 'seedance-2-5', input: { prompt: 'A red fox running through snow', duration: 5, resolution: '720p' } },
  { maxWait: 10 * 60_000 },
);
task.output;          // { video_url: 'https://cdn…/out.mp4', … }
task.cost;            // "1.4071"
client.tasks.outputUrls(task); // every result URL, main artefact first
```

It throws `TaskFailedError` for a failed or canceled task, and `WaitTimeoutError` (with the last state)
after `maxWait`. `TaskFailedError` carries the task (whose `cost` is `"0.0000"` when refunded) and
`code`, the task's `error.code`: absent for a cancellation.

The building blocks are available on their own:

```ts
const created = await client.tasks.create({ model, input, webhook_url, metadata: { order_id: '42' } }, { wait: 30 });
const done = await client.tasks.wait(created.id, { maxWait: 300_000, pollInterval: 2_000 });
await client.tasks.cancel(created.id);
const one = await client.tasks.retrieve(created.id);
```

`wait()` resolves with any terminal task (`succeeded`, `failed` or `canceled`) and throws only
`WaitTimeoutError` or the error of a poll: check `status` yourself. Only `run()` throws
`TaskFailedError`.

A poll that fails for a passing reason (a lost connection, a timeout, `408`, `429` or a 5xx) does not
end the wait: the SDK keeps polling until `maxWait` (then `WaitTimeoutError`), and throws the last error only
when no poll has been answered for 5 minutes. A poll that stalls is cut at that point too (after 10 seconds at the earliest). Once the task exists, every error `run()` and `wait()` throw carries
its ID in `taskId` and in the message. The task may still be running: wait for it again with that
ID, because a second `run()` creates, and charges, a second task.

Download results without handing your key to the CDN — the SDK fetches result URLs itself, without
credentials:

```ts
import { saveTo } from '@vber.ai/sdk/node'; // Node, Bun, Deno

const file = await client.tasks.download(task);        // main artefact; { index } picks another
await saveTo(file, 'fox.mp4');                        // streams to disk
const bytes = await (await client.tasks.download(task)).bytes(); // or keep it in memory
```

Result files expire at `task.expires_at` (7 days by default). A download that fails at the CDN throws
the class of its status (`NotFoundError` for an expired or deleted file) with the message
`could not download the file: HTTP 404 from <host>`; the storage's own response is left out. A connection
lost during the download throws `APIConnectionError` and is not retried. `saveTo` writes to a temporary
file beside the target and renames it at the end, so a cut download leaves no partial file and does not
damage an existing one. A target in a directory where no file can be created, but
that can itself be written, is written in place, and a cut download then leaves it partial.

### Results with several files

A 3D model, a layered image or a video with its last frame comes as several files: the result, other
formats, textures, a material, previews. `outputFiles(task)` lists each of them once, the result first, with what
it is; `saveAll` saves them all:

```ts
import { saveAll } from '@vber.ai/sdk/node'; // Node, Bun, Deno

for (const f of client.tasks.outputFiles(task)) {
  console.log(f.filename, f.type, f.role, f.format, f.name); // no role: the result itself
}
const saved = await saveAll(client, task, './out'); // ./out/<task id>/<filename>
console.log(saved.map((s) => s.path));
```

- Choose by `role`, `format` and `name`, not by position. A role this version does not know is passed on
  as it is.
- Files that refer to each other by name (an OBJ, its MTL and textures; a glTF and its `.bin`) keep the names the
  API gives them, spaces and other letters included, in one directory, so they still find each other. Other files are named after their role, name and
  place: `texture-base-color-1.png`. No two share a name.
- `size` is in bytes and `contentType` says what the bytes are: a texture keeps its name, such as `wood.png`, also
  when it holds a JPEG.
- A file already in the directory is kept. When some files fail, the others are still saved and `saveAll`
  throws `DownloadError` with both lists; the next call fetches only the missing ones.
- An expired link is renewed by reading the task again. Once `output_expired` is true the files are gone.
- A video result lists the video first, stills such as the last frame last; `client.tasks.outputUrls(task)` has the same
  order.

## Queue and cancellation

Your account has a concurrency limit per model category (`text`, `image`, `video`, `audio`,
`3d`, `embedding`), and some models have a limit of their own; every request to a model counts in exactly
one pool. A task over its pool's limit is not refused: it is accepted as `queued` with a queue
position, `queue_position` (1 = next to start), and starts in creation order as slots free. Its
price is fixed and its amount authorized when it is created; while it waits it holds no slot.
`onUpdate` sees every state the SDK polls:

```ts
const task = await client.tasks.run(
  { model: 'seedance-2-5', input: { prompt: 'A red fox running through snow' } },
  {
    maxWait: 30 * 60_000,
    onUpdate: (t) => console.log(t.status === 'queued' ? `queued, position ${t.queue_position}` : t.status),
  },
);
```

Only a task that is still `queued` can be canceled: it is free and the authorized amount is released
in full. Once the task has started (`processing`), canceling throws `TaskNotCancellableError` (409
`task_not_cancellable`) and the task is not affected; it is charged only for what it produces. A
running task can return to `queued` (its place kept) and is then cancelable again, free. A canceled
task carries its `cost`: free when it was canceled while queued, possibly charged when support
stopped it after it started:

```ts
import { TaskNotCancellableError, isCancellable } from '@vber.ai/sdk';

if (isCancellable(created)) {
  try {
    await client.tasks.cancel(created.id); // status "canceled", cost "0.0000"
  } catch (e) {
    if (!(e instanceof TaskNotCancellableError)) throw e; // it started in the meantime
  }
}
```

- `queue_position` is a place in your own queue, not a time estimate; `queued_at` and `started_at`
  tell when the task began waiting and when it started.
- A full queue refuses the create with `QueueFullError` (429 `queue_full`): nothing is created or
  charged, and `details` (`category`, `model`, `queued`, `queue_limit`) names the pool. A task that
  waits longer than the maximum queue time fails with `queue_timeout` and is not charged.
- `maxWait` bounds only your wait: after it, `WaitTimeoutError` carries the last state and the task
  carries on, queued or running.
- Synchronous requests never queue: over the limit they are refused with `RateLimitError`
  (`concurrency_limit_exceeded`). Their responses report the pool in `_meta.concurrency`: `limit` is
  the pool's limit, `remaining` how many more requests you can start now — the pool's free slots, or
  fewer when your API key's own concurrency limit leaves fewer. A refusal by the key's own limit names
  no pool (`details` has the key's `limit` and `in_use`, no `category`) and sends no `X-Concurrency-*`
  headers. Synchronous requests share the pool with your tasks, so heavy synchronous traffic delays
  the queued tasks of the same pool.
- `account.retrieve()` lists each pool's limit with what is in use and queued. A model listed in
  `concurrency.models` has a pool of its own; every other model counts in its category's pool.

## Lists and pagination

`tasks.list()` returns one page; iterating it walks every following page lazily.

```ts
const page = await client.tasks.list({ status: 'succeeded', limit: 50 });
page.data;          // this page
page.hasNextPage(); // and page.getNextPage()
for await (const task of page) {
  // every task, newest first
}
```

## Images, embeddings, audio

```ts
const images = await client.images.generate({ model: 'seedream-5-5', prompt: 'A red fox in fresh snow', size: '1024x1024' });
images.data[0].url;

const edited = await client.images.edit({ model, prompt: 'Snowy pine forest background', image: await readFile('fox.png') });
// image / mask: URLs are sent as JSON, Blob / Uint8Array / ArrayBuffer as multipart

const vectors = await client.embeddings.create({ model, input: ['red fox', 'arctic fox'] });

const speech = await client.audio.speech.create({ model, input: 'Red foxes hunt by sound.', voice });
speech._meta.cost;                      // charge from X-Cost
await saveTo(speech, 'fox.mp3');

const text = await client.audio.transcriptions.create({ model, file: audioBytes, filename: 'clip.mp3' });
```

On Node 18 the first multipart upload (bytes sent to `images.edit`, `audio.transcriptions` or
`videos.create`) prints a one-time `ExperimentalWarning` about `buffer.File`. It comes from Node's own
`FormData`, not from the SDK; Node 20 and newer print nothing.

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

```ts
import { readUpload } from '@vber.ai/sdk/node';

const { data, filename, contentType } = await readUpload('first-frame.png');
const file = await client.files.upload(data, { filename, contentType });
await client.tasks.run({ model: 'seedance-2-5', input: { prompt, image_url: file.url } });
```

A file that fails validation (its content is not of the type it was sent as, for example) throws
`FileRejectedError`. It extends `VberError`, not `APIError`, so handle it separately.

A URL parameter also takes the address of a file you host. It is read when the request runs, so it must
stay publicly reachable, without a sign-in, until the request has finished; a task can wait in the
queue first. A file that cannot be read, or that the model does not take, fails with
`InputUnprocessableError` and the reason in its message; a task that was already created fails with the code
`input_unprocessable`. An uploaded file avoids both: it stays readable until it expires, and its type and
size are checked before you use it. The types and size a parameter takes are in its `x-file` in the
model's `input_schema`. The Files guide in the
[documentation](https://www.vber.ai/docs) has the size limits.

## Asset library

Files uploaded with `purpose: "library"` stay in the account's asset library until you delete them
(one-off inputs expire after a day). The library is deduplicated by SHA-256: uploading bytes it
already holds returns the existing file and sends nothing. A library file is usable as an input by
its id (`file_…`) wherever a URL is accepted. `list` filters by folder, type, tag and name; `update`
renames, moves and re-tags; `delete` frees the space; `downloadContent` fetches the bytes; `usage`
reports the quota (`bytes_used` of `bytes_limit`) with the folders.

**The library is opened once.** Nothing can be added to the asset library before the account has
opened it: in the console under Library, or with `client.files.enable()`. Opening is free and done once per
account, and the platform may require the account to have paid a total amount first (`min_paid`;
`"0.0000"` means there is no condition). `usage` says where the account stands: `enabled`, and
while the library is not open `min_paid`, `paid` and `eligible` (whether opening it would succeed now).
Before that amount is reached, opening fails with a `BadRequestError` (`invalid_parameter`) whose message
names both amounts, and a library upload fails with `invalid_parameter` on `purpose`. `upload`
never opens the library for you.

```ts
const library = await client.files.usage();
if (!library.enabled) {
  if (library.eligible) await client.files.enable(); // once per account, free
  else console.log(`opens at ${library.min_paid} paid in total; ${library.paid} so far`);
}
```

```ts
const asset = await client.files.upload(data, {
  filename,
  contentType,
  purpose: 'library',
  folder: 'characters/fox',
  tags: ['reference'],
});
await client.tasks.run({ model: 'seedance-2-5', input: { prompt, image_url: asset.id } });

for await (const f of await client.files.list({ folder: 'characters', recursive: true })) console.log(f.id, f.filename);
const usage = await client.files.usage();
console.log(`${usage.bytes_used} of ${usage.bytes_limit} bytes`, usage.folders);
```

## Account and models

```ts
const account = await client.account.retrieve();
account.available;           // what can be authorized right now
account.concurrency.categories; // per category: limit, in_use, queued, next_tier
account.concurrency.models;     // models with a pool of their own

const models = await client.models.list({ modality: 'video' });
const detail = await client.models.retrieve('seedance-2-5'); // input_schema, output_schema, pricing
```

With a key the prices are your account's; with `apiKey: null` the public prices.

A model being retired has `status` `"deprecated"` and keeps working. `retires_at` (Unix seconds; `undefined` when no
end time is set) is when it stops: from then on it leaves the list and calls to it fail with
`model_retired` for 90 days, then with `model_not_found`. `replacement` is the ID of the model to move to, when one is named.

A model with `status` `"preview"` is one your account may call before it is on sale: it is never in the list, only
its detail has that status, and its parameters and prices may still change. To an account that may
not call it the name does not exist (`model_not_found`).

## Compatibility surfaces

OpenAI Videos, Anthropic Messages and OpenAI Responses are available too, for code that already speaks them:

```ts
const video = await client.videos.create({ model: 'seedance-2-5', prompt, seconds: '5', size: '1280x720' }, { wait: 30 });
const mp4 = await client.videos.downloadContent(video.id);                 // or { variant: 'thumbnail' }

const message = await client.messages.create({ model, max_tokens: 1024, messages });
for await (const event of await client.messages.create({ model, max_tokens: 1024, messages, stream: true })) { /* … */ }

const response = await client.responses.create({ model, input: 'Write a tagline.' });
```

## Errors

Every API error is an `APIError` with `status`, `type`, `code`, `message`, `param`, `requestId` and
`retryAfter`. The class follows the error `code`:

| Class | HTTP | Codes |
|---|---|---|
| `BadRequestError` | 400 | `invalid_parameter`, `missing_parameter`, `unsupported_parameter`, `invalid_json` |
| `AuthenticationError` | 401 | `invalid_api_key`, `revoked_api_key` |
| `BillingError` | 402 | `insufficient_balance`, `spend_limit_exceeded`, `account_restricted` |
| `MaxCostEstimateExceededError` | 402 | `max_cost_estimate_exceeded` |
| `PermissionDeniedError` | 403 | `account_suspended`, `ip_not_allowed`, `scope_not_allowed` |
| `NotFoundError` | 404 | `model_not_found`, `resource_not_found` |
| `ModelRetiredError` | 404 | `model_retired` |
| `ConflictError` | 409 | `request_in_progress` |
| `TaskNotCancellableError` | 409 | `task_not_cancellable` |
| `IdempotencyKeyReusedError` | 422 | `idempotency_key_reused` |
| `ContentRejectedError` | 422 | `content_rejected` |
| `InputUnprocessableError` | 422 | `input_unprocessable` |
| `RateLimitError` | 429 | `concurrency_limit_exceeded`, `rate_limit_exceeded`, `rejection_rate_exceeded` |
| `QueueFullError` | 429 | `queue_full` |
| `InternalServerError` | 500 | `internal_error` |
| `GenerationFailedError` | 502 | `generation_failed` |
| `ServiceUnavailableError` | 503 | `service_unavailable` |
| `GatewayTimeoutError` | 504 | `timeout` |

`MaxCostEstimateExceededError` extends `BillingError`; the three 422 classes extend `UnprocessableEntityError`;
the 5xx classes extend `ServerError`.
Client-side failures are `APIConnectionError` and its subclass `APITimeoutError`, `WaitTimeoutError`,
`TaskFailedError` and `FileRejectedError` (an upload that failed validation); all of them extend `VberError`.

`TaskNotCancellableError` extends `ConflictError` and `QueueFullError` extends `RateLimitError`.
`queue_timeout` is never thrown by a call: it is the `code` of the `TaskFailedError` of a task that
waited longer than the maximum queue time (not charged).

```ts
import { BillingError, QueueFullError, APIError } from '@vber.ai/sdk';

try {
  await client.tasks.create({ model, input });
} catch (e) {
  if (e instanceof QueueFullError) {
    console.log(`${e.details?.queued} tasks already queued; retry in ${e.retryAfter}s or cancel some`);
  } else if (e instanceof BillingError) {
    // top up
  } else if (e instanceof APIError) {
    console.error(e.code, e.message, e.requestId); // quote the request id to support
  } else throw e;
}
```

A model that was on sale and was retired within the last 90 days answers `model_retired` instead of
`model_not_found`. `ModelRetiredError` extends `NotFoundError`, so a handler for a missing model still catches it; it is
never retried and nothing is charged. `retiredAt` is when the model was retired (Unix seconds) and `replacement`
the ID of the model to use instead: `null` when none is named or it is no longer on sale. After 90 days the ID
answers `model_not_found` like any unknown name. A replacement can take different input and has its own
price: read its model detail before switching.

```ts
import { ModelRetiredError } from '@vber.ai/sdk';

try {
  await client.tasks.create({ model, input });
} catch (e) {
  if (!(e instanceof ModelRetiredError)) throw e;
  // retiredAt is Unix seconds; replacement is null when no model is named
  console.warn(`${model} was retired; switch to ${e.replacement ?? 'another model'}`);
}
```

`message` may be a sanitised explanation from the model backend: treat it as untrusted text.

## Retries, timeouts and idempotency

- Connection errors, timeouts, `429` and `503` are retried `maxRetries`
  times with exponential backoff (0.5 s, 1 s, 2 s … with jitter), waiting exactly `Retry-After` when
  the API sends it. A `Retry-After` longer than `maxRetryDelay` is thrown at once so you can decide.
  Never retried: `409 task_not_cancellable`, and a `429 concurrency_limit_exceeded` whose
  `details.limit` is `0` (the model is not available to your account, or your API key's own
  concurrency limit is 0).
- Every POST carries an `Idempotency-Key` (`sdk-<uuid>`), the same on every retry: the API replays
  the first result instead of running and charging twice. Pass your own `idempotencyKey` to make a
  request safe to repeat across processes (keys are kept for 24 hours).
- A `409 request_in_progress` means an earlier attempt of the same call is still running. It does
  not count as a retry: the call is repeated under the same key for up to 10 minutes (`maxRetries` 0
  turns this off), so you get the first result instead of an error. Every error of a POST carries
  the key it was sent under in `idempotencyKey`: to try again, repeat the same call with that key. A
  new key could run and charge it twice.
  That holds after a `200` as well: a stream that fails or breaks off, and an answer that cannot be
  read, carry the key too.
  The reason of your own `signal` carries no key: pass
  `idempotencyKey` when you may repeat a call you abort.
- `timeout` bounds one attempt, reading the response body included: a connection that is lost or stalls
  in the middle of a response is retried like one that never answered. Streams and downloads are
  bounded until their headers arrive, then by your `signal`, and are not retried once they have begun.
- `wait` on a create raises the timeout of that call when it would end before the wait does. A `fetch` of
  your own with a timeout of its own: keep that at 75 s or more, the longest a `Prefer: wait` call takes.

## Webhooks

Verify every delivery over the **raw** body before trusting it. Verification uses Web Crypto, so it
is `async` and works on every runtime:

```ts
import { verifyWebhook, WebhookVerificationError } from '@vber.ai/sdk';

app.post('/hooks/vber', express.raw({ type: 'application/json' }), async (req, res) => {
  try {
    const event = await verifyWebhook(req.body, req.headers, { secret: process.env.VBER_WEBHOOK_SECRET });
    if (event.type === 'task.succeeded') await deliver(event.data); // the full task snapshot
    res.sendStatus(204);
  } catch (e) {
    if (e instanceof WebhookVerificationError) return res.sendStatus(400);
    throw e;
  }
});
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`; during a secret
  rotation the header carries one `v1` per active secret, and `secret` may be an array.
- Signatures older than `tolerance` seconds (default 300) are refused, against replays.
- Delivery is at least once and unordered: de-duplicate on `event.id` (the `X-Event-Id` header).
- `signWebhook(body, secret, timestamp)` produces a header for testing your own handler.

## Money

Money is a USD decimal string, never a float. Amounts (`cost`, `cost_estimate`, `balance`,
`available`, `min_charge`, limits) have exactly four places (`"1.3955"`); catalogue unit prices
(`PriceItem.price`) have 4 to 9 (`"0.2790924"`) and are never rounded: a charge sums quantity × unit
price and rounds up once to $0.0001. The helpers parse both exactly:

```ts
import { toNanoUSD, formatUSD } from '@vber.ai/sdk';

const total = tasks.map((t) => toNanoUSD(t.cost ?? '0')).reduce((a, b) => a + b, 0n);
formatUSD(total); // "12.4310"
formatUSD(30n * toNanoUSD('0.2790924')); // "8.3728": 30 s, rounded up once
```

A price line with `increment` is charged by the started unit: the quantity is rounded up to a multiple of it before the
price applies (`"1"` on `output_second`: every started second). A line with an `output.` condition is charged
per returned file, each rounded by itself. `quote()` does this arithmetic for you.

## Response metadata

Every object returned by the API carries a non-enumerable `_meta`: `requestId`, `cost` (`X-Cost`),
`rateLimit`, `concurrency` (from `X-Concurrency-*` on a synchronous generation response: the `limit`
of the pool it counted in and `remaining`, how many more requests you can start now — the pool's free
slots, or fewer when your API key's own concurrency limit leaves fewer; absent when the pool is
unlimited), `idempotencyKey`, `status` and the raw `headers`. It never appears in `JSON.stringify`.
