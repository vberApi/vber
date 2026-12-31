---
title: Python SDK
description: The official Python client — sync and asyncio, fully typed, built on httpx.
sdk: python
package: vber
version: 0.4.0
install: pip install vber
order: 2
---

# Python SDK

`vber` wraps the whole public API in a typed client for Python 3.10+. `Vber` is synchronous,
`AsyncVber` is the asyncio twin with the same methods; both are built on `httpx` and ship
`py.typed`. 繁體中文版：[`DOCS.zh-TW.md`](DOCS.zh-TW.md).

## Install

```sh
pip install vber        # or: uv add vber / poetry add vber
```

The model IDs in the samples are examples; the [models page](https://www.vber.ai/models) lists the ones on sale.

## Configure

```python
from vber import Vber, AsyncVber

client = Vber(timeout=120, max_retries=3)   # api_key defaults to VBER_API_KEY
async_client = AsyncVber()
```

| Argument | Default | Meaning |
|---|---|---|
| `api_key` | `VBER_API_KEY` | Your key (`sk-vb-…`). Pass `None` to read the public catalogue anonymously. |
| `base_url` | `VBER_BASE_URL`, then `https://api.vber.ai` | API origin; a trailing `/v1` is accepted. |
| `timeout` | `600` | Seconds one attempt may wait to connect, or for the next bytes of the response. |
| `max_retries` | `2` | Retries after connection errors, timeouts, `429` and `503`; `0` also turns off the wait for a request still running. |
| `max_retry_delay` | `60` | Longest `Retry-After` waited out automatically; a longer one is raised at once. |
| `default_headers` | — | Extra headers on every API request (never sent to result downloads). |
| `webhook_secret` | `VBER_WEBHOOK_SECRET` | Secret(s) for `client.webhooks.verify()`. |
| `http_client` | — | Your own `httpx.Client` / `httpx.AsyncClient` (proxies, transports, tests). |

Every method also accepts per-call options as keyword arguments: `idempotency_key`, `timeout`,
`max_retries`, `extra_headers` and `extra_body` (extra top-level members, such as model parameters
from the model's `input_schema`). Use the clients as context managers to close their connections.

## Chat

```python
completion = client.chat.completions.create(
    model="seed-2-1-turbo",
    messages=[
        {"role": "system", "content": "You are a concise copywriter."},
        {"role": "user", "content": "Write a one-line tagline for a documentary about red foxes."},
    ],
)
completion.choices[0].message.content
completion.usage.cost  # "0.0001" — the final charge, 4 decimals
```

Stream with `stream()`. The final chunk carries the usage and the charge; `final_completion()` joins
everything into one completion, `text()` yields only the text.

```python
stream = client.chat.completions.stream(model="seed-2-1-turbo", messages=messages)
for chunk in stream:
    if chunk.choices:
        print(chunk.choices[0].delta.content or "", end="", flush=True)
if stream.usage:
    print(stream.usage.cost)

completion = client.chat.completions.stream(model=model, messages=messages).final_completion()
```

`stream.close()` (or a `with` block) cancels the request; the tokens produced so far are charged. An
error after output started is raised from the loop as a typed error; a connection lost mid-way is an
`APIConnectionError`, and the stream is not retried.

Asyncio is identical with `await` and `async for`, `text()`, `final_completion()` and `async with`
included:

```python
async with AsyncVber() as client:
    stream = await client.chat.completions.stream(model=model, messages=messages)
    async for chunk in stream:
        ...

    async with await client.chat.completions.stream(model=model, messages=messages) as stream:
        async for text in stream.text():
            print(text, end="", flush=True)
    if stream.usage:
        print(stream.usage.cost)
```

### Files in messages

`chat_inputs` of the model detail lists the kinds of file a model reads in its messages: `image`, `audio`,
`video`, `document`. Without it the model reads text only.

```python
review = client.chat.completions.create(
    model=model,
    messages=[
        {
            "role": "user",
            "content": [
                {"type": "file", "file": {"file_id": file.id}, "cache_control": {"type": "ephemeral"}},
                {"type": "video_url", "video_url": {"url": "https://example.com/demo.mp4"}},
                {"type": "text", "text": "Does the video follow the brief?"},
            ],
        }
    ],
)
```

A `file` part takes the `file_id` of an [upload](#files), or `file_data` with a `data:` URI or an HTTPS
URL. `messages` carries documents as `document` blocks and `responses` as `input_file` parts. How many
files a request holds and how large they may be is in `x-chat-files` of `messages` in the model's
`input_schema`; a file outside those limits fails with `input_unprocessable`. `cache_control` caches
the prompt up to and including that part, on models that support it; other models ignore it.
`usage.prompt_tokens_details` has the tokens billed apart: `cached_tokens`, `cache_write_tokens`,
`audio_tokens` and `cached_audio_tokens`.

## Quotes

Every generating resource has `quote()`: the request is validated and priced (`dry_run`), nothing
runs and nothing is charged.

```python
quote = client.tasks.quote(model="seedance-2-5", input={"prompt": prompt, "duration": 5})
quote.cost_estimate  # "1.4071": a conservative estimate, not a cap
quote.charge_basis   # "actual_usage": the charge is the price of what the model actually used
```

Available on `chat.completions`, `embeddings`, `images`, `audio.speech`, `tasks`, `videos`,
`messages` and `responses`. The quote is not a cap: the final charge follows the actual usage
(tokens, images, output seconds …), usually below the quote, and above it when the model used more than estimated, whether or not the call carries `max_cost_estimate`.

## Estimate limit

Every billable call takes `max_cost_estimate`, a limit on its cost estimate in USD (a string with at
most 4 decimals). A request whose estimate is above it raises `MaxCostEstimateExceededError` (402)
before any work; a chat sent without `max_tokens` has its output limit lowered to what it affords (it may end with finish reason `length`). It checks the estimate only: the charge follows
the actual usage and can be above it. Set it on every call an agent or a batch job makes, so a call
whose estimate is higher than expected does not start.

```python
try:
    task = client.tasks.run(model="seedance-2-5", input={"prompt": prompt, "duration": 10}, max_cost_estimate="3.0000")
except vber.MaxCostEstimateExceededError as e:
    print(e.message)  # nothing ran, nothing was charged
```

`quote()` with `max_cost_estimate` returns the quote of the request sent with it (`quote.max_cost_estimate`), or raises the
same error when the estimate is above it.

## Video and other long-running tasks

`tasks.run()` creates the task with `Prefer: wait` (tasks that finish within a minute come back in the
same call), polls with a growing interval otherwise, and returns the succeeded task:

```python
task = client.tasks.run(
    model="seedance-2-5",
    input={"prompt": "A red fox running through snow", "duration": 5, "resolution": "720p"},
    max_wait=600,
)
task.output       # {"video_url": "https://cdn…/out.mp4", …}
task.cost         # "1.4071"
task.output_urls()  # every result URL, main artefact first
```

It raises `TaskFailedError` (with `code` and the task, whose `cost` is `"0.0000"` when refunded) for a
failed or canceled task and `WaitTimeoutError` (with the last state) after `max_wait` seconds.

The building blocks are available on their own:

```python
created = client.tasks.create(model=model, input=inputs, webhook_url=url, metadata={"order_id": "42"}, wait=30)
done = client.tasks.wait(created.id, max_wait=300, poll_interval=2)
client.tasks.cancel(created.id)
client.tasks.retrieve(created.id)
```

`wait()` returns any terminal task (`succeeded`, `failed` or `canceled`) and raises only a
`WaitTimeoutError` or the error of a poll: check `status` yourself. Only `run()` raises
`TaskFailedError`.

A poll that fails for a passing reason (a lost connection, a timeout, `408`, `429` or a 5xx) does not
end the wait: the SDK keeps polling until `max_wait` (then `WaitTimeoutError`), and raises the last error only
when no poll has been answered for 5 minutes. A poll that stalls is cut at that point too (after 10 seconds at the earliest). Once the task exists, every error `run()` and `wait()` raise carries
its ID in `task_id` and in the message. The task may still be running: wait for it again with that
ID, because a second `run()` creates, and charges, a second task.

Download results without handing your key to the CDN:

```python
client.tasks.download_to(task, "fox.mp4")      # streams to disk, returns the bytes written
data = client.tasks.download(task).content     # or in memory; index= picks another result
```

A failed download raises the error class of its HTTP status (`PermissionDeniedError` for a 403, for
example). Its message names only the status and the host, such as
`could not download the file: HTTP 403 from cdn.vber.ai`; the storage's own response body is not kept.
A connection lost during the download raises `APIConnectionError` and is not retried. `download_to` (and
`write_to`) writes to a temporary file beside the target and renames it at the end, so a cut download
leaves no partial file and does not damage an existing one. A target in a directory where no file can be created, but
that can itself be written, is written in place, and a cut download then leaves it partial.

Result files expire at `task.expires_at` (7 days by default).

### Results with several files

A 3D model, a layered image or a video with its last frame comes as several files: the result, other
formats, textures, a material, previews. `output_files()` lists each of them once, the result first, with what
it is; `download_all` saves them all:

```python
for f in task.output_files():
    print(f.filename, f.type, f.role, f.format, f.name)  # role None: the result itself

try:
    saved = client.tasks.download_all(task, "out")  # out/<task id>/<filename>
    print([s.path for s in saved])
except vber.DownloadError as e:
    print(len(e.saved), "saved;", [f.filename for f, _ in e.failed], "missing: call it again")
```

- Choose by `role`, `format` and `name`, not by position. A role this version does not know is passed on
  as it is.
- Files that refer to each other by name (an OBJ, its MTL and textures; a glTF and its `.bin`) keep the names the
  API gives them, spaces and other letters included, in one directory, so they still find each other. Other files are named after their role, name and
  place: `texture-base-color-1.png`. No two share a name.
- `size` is in bytes and `content_type` says what the bytes are: a texture keeps its name, such as `wood.png`, also
  when it holds a JPEG.
- A file already in the directory is kept. When some files fail, the others are still saved and `download_all`
  raises `DownloadError` with both lists; the next call fetches only the missing ones.
- An expired link is renewed by reading the task again. Once `output_expired` is true the files are gone.
- A video result lists the video first, stills such as the last frame last; `output_urls()` has the same
  order.

## Queue and cancellation

Your account has a concurrency limit per model category (`text`, `image`, `video`, `audio`,
`3d`, `embedding`), and some models have a limit of their own; every request to a model counts in exactly
one pool. A task over its pool's limit is not refused: it is accepted as `queued` with a queue
position, `queue_position` (1 = next to start), and starts in creation order as slots free. Its
price is fixed and its amount authorized when it is created; while it waits it holds no slot.
`on_update` sees every state the SDK polls:

```python
def show(t: vber.Task) -> None:
    print(f"queued, position {t.queue_position}" if t.status == "queued" else t.status)

task = client.tasks.run(
    model="seedance-2-5",
    input={"prompt": "A red fox running through snow"},
    max_wait=1800,
    on_update=show,
)
```

Only a task that is still `queued` can be canceled: it is free and the authorized amount is released
in full. Once the task has started (`processing`), canceling raises `TaskNotCancellableError` (409
`task_not_cancellable`) and the task is not affected; it is charged only for what it produces. A
running task can return to `queued` (its place kept) and is then cancelable again, free. A canceled
task carries its `cost`: free when it was canceled while queued, possibly charged when support
stopped it after it started:

```python
if created.is_cancellable:
    try:
        client.tasks.cancel(created.id)  # status "canceled", cost "0.0000"
    except vber.TaskNotCancellableError:
        pass  # it started in the meantime
```

- `queue_position` is a place in your own queue, not a time estimate; `queued_at` and `started_at`
  tell when the task began waiting and when it started.
- A full queue refuses the create with `QueueFullError` (429 `queue_full`): nothing is created or
  charged, and `details` (`category`, `model`, `queued`, `queue_limit`) names the pool. A task that
  waits longer than the maximum queue time fails with `queue_timeout` and is not charged.
- `max_wait` bounds only your wait: after it, `WaitTimeoutError` carries the last state and the task
  carries on, queued or running.
- Synchronous requests never queue: over the limit they are refused with `RateLimitError`
  (`concurrency_limit_exceeded`). Their responses report the pool in `.meta.concurrency`: `limit` is
  the pool's limit, `remaining` how many more requests you can start now — the pool's free slots, or
  fewer when your API key's own concurrency limit leaves fewer. A refusal by the key's own limit names
  no pool (`details` has the key's `limit` and `in_use`, no `category`) and sends no `X-Concurrency-*`
  headers. Synchronous requests share the pool with your tasks, so heavy synchronous traffic delays
  the queued tasks of the same pool.
- `account.retrieve()` lists each pool's limit with what is in use and queued. A model listed in
  `concurrency.models` has a pool of its own; every other model counts in its category's pool.

## Lists and pagination

```python
page = client.tasks.list(status="succeeded", limit=50)
page.data              # this page
page.has_next_page()   # and page.get_next_page()
for task in page:      # every task, fetching the next pages lazily
    ...
```

With `AsyncVber`, `async for task in await client.tasks.list()`.

## Images, embeddings, audio

```python
images = client.images.generate(model="seedream-5-5", prompt="A red fox in fresh snow", size="1024x1024")
images.data[0].url

edited = client.images.edit(model=model, prompt="Snowy pine forest background", image=Path("fox.png"))
# image / mask: URL strings go as JSON; bytes, paths, (name, bytes[, type]) or files as multipart

vectors = client.embeddings.create(model=model, input=["red fox", "arctic fox"])

speech = client.audio.speech.create(model=model, input="Red foxes hunt by sound.", voice=voice)
speech.meta.cost               # charge from X-Cost
speech.write_to("fox.mp3")

text = client.audio.transcriptions.create(model=model, file=Path("clip.mp3"))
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

```python
file = client.files.upload(Path("first-frame.png"))
client.tasks.run(model="seedance-2-5", input={"prompt": prompt, "image_url": file.url})
```

A file that fails validation (its content is not of the type it was sent as, for example) raises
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

Files uploaded with `purpose="library"` stay in the account's asset library until you delete them
(one-off inputs expire after a day). The library is deduplicated by SHA-256: uploading bytes it
already holds returns the existing file and sends nothing. A library file is usable as an input by
its id (`file_…`) wherever a URL is accepted. `files.list` filters by folder, type, tag and name;
`files.update` renames, moves and re-tags; `files.delete` frees the space; `files.download_content`
fetches the bytes; `files.usage` reports the quota (`bytes_used` of `bytes_limit`) with the folders.

**The library is opened once.** Nothing can be added to the asset library before the account has
opened it: in the console under Library, or with `client.files.enable()`. Opening is free and done once per
account, and the platform may require the account to have paid a total amount first (`min_paid`;
`"0.0000"` means there is no condition). `files.usage` says where the account stands: `enabled`, and
while the library is not open `min_paid`, `paid` and `eligible` (whether opening it would succeed now).
Before that amount is reached, opening fails with a `BadRequestError` (`invalid_parameter`) whose message
names both amounts, and a library upload fails with `invalid_parameter` on `purpose`. `files.upload`
never opens the library for you.

```python
library = client.files.usage()
if not library.enabled:
    if library.eligible:
        client.files.enable()  # once per account, free
    else:
        print(f"opens at {library.min_paid} paid in total; {library.paid} so far")
```

```python
file = client.files.upload(Path("fox.png"), purpose="library", folder="characters/fox", tags=["reference"])
client.tasks.run(model="seedance-2-5", input={"prompt": prompt, "image_url": file.id})

for f in client.files.list(folder="characters/fox"):   # every file, fetching the next pages lazily
    print(f.filename, f.size, f.tags)

usage = client.files.usage()
print(f"{usage.bytes_used} of {usage.bytes_limit} bytes in {usage.files} files")
```

## Account and models

```python
account = client.account.retrieve()
account.available             # what can be authorized right now
account.concurrency.categories  # per category: limit, in_use, queued, next_tier
account.concurrency.models      # models with a pool of their own

models = client.models.list(modality="video")
detail = client.models.retrieve("seedance-2-5")   # input_schema, output_schema, pricing
```

With a key the prices are your account's; with `api_key=None` the public prices.

A model being retired has `status` `"deprecated"` and keeps working. `retires_at` (Unix seconds; `None` when no
end time is set) is when it stops: from then on it leaves the list and calls to it fail with
`model_retired` for 90 days, then with `model_not_found`. `replacement` is the ID of the model to move to, when one is named.

A model with `status` `"preview"` is one your account may call before it is on sale: it is never in the list, only
its detail has that status, and its parameters and prices may still change. To an account that may
not call it the name does not exist (`model_not_found`).

## Compatibility surfaces

OpenAI Videos, Anthropic Messages and OpenAI Responses are available too, for code that already speaks them:

```python
video = client.videos.create(model="seedance-2-5", prompt=prompt, seconds="5", size="1280x720", wait=30)
mp4 = client.videos.download_content(video.id)          # or variant="thumbnail"

message = client.messages.create(model=model, max_tokens=1024, messages=messages)
message.text
for event in client.messages.stream(model=model, max_tokens=1024, messages=messages):
    ...

response = client.responses.create(model=model, input="Write a tagline.")
response.output_text
```

## Errors

Every API error is an `APIError` with `status`, `type`, `code`, `message`, `param`, `request_id`,
`retry_after` and `details`. The class follows the error `code`:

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

`MaxCostEstimateExceededError` extends `BillingError`, the 422 classes `UnprocessableEntityError`, the 5xx
classes `ServerError`. Client-side failures are `APIConnectionError` and its subclass
`APITimeoutError`, `WaitTimeoutError`, `TaskFailedError` and `FileRejectedError` (an upload that failed
validation); all of them extend `VberError`.

`TaskNotCancellableError` extends `ConflictError` and `QueueFullError` extends `RateLimitError`.
`queue_timeout` is never raised by a call: it is the `code` of the `TaskFailedError` of a task that
waited longer than the maximum queue time (not charged).

```python
import vber

try:
    client.tasks.create(model=model, input=inputs)
except vber.QueueFullError as e:
    print(f"{e.details['queued']} tasks already queued; retry in {e.retry_after}s or cancel some")
except vber.BillingError:
    ...  # top up
except vber.APIError as e:
    print(e.code, e.message, e.request_id)  # quote the request id to support
```

A model that was on sale and was retired within the last 90 days answers `model_retired` instead of
`model_not_found`. `ModelRetiredError` extends `NotFoundError`, so a handler for a missing model still catches it; it is
never retried and nothing is charged. `retired_at` is when the model was retired (Unix seconds) and `replacement`
the ID of the model to use instead: `None` when none is named or it is no longer on sale. After 90 days the ID
answers `model_not_found` like any unknown name. A replacement can take different input and has its own
price: read its model detail before switching.

```python
try:
    client.tasks.create(model=model, input=inputs)
except vber.ModelRetiredError as e:
    # retired_at is Unix seconds; replacement is None when no model is named
    print(f"{model} was retired; switch to {e.replacement or 'another model'}")
```

`message` may be a sanitised explanation from the model backend: treat it as untrusted text.

## Retries, timeouts and idempotency

- Connection errors, timeouts, `429` and `503` are retried `max_retries`
  times with exponential backoff (0.5 s, 1 s, 2 s … with jitter), waiting exactly `Retry-After` when
  the API sends it. A `Retry-After` longer than `max_retry_delay` is raised at once. Never retried:
  `409 task_not_cancellable`, and a `429 concurrency_limit_exceeded` whose `details["limit"]` is `0`
  (the model is not available to your account, or your API key's own concurrency limit is 0).
- Every POST carries an `Idempotency-Key` (`sdk-<uuid>`), the same on every retry: the API replays
  the first result instead of running and charging twice. Pass your own `idempotency_key=` to make a
  request safe to repeat across processes (keys are kept for 24 hours).
- A `409 request_in_progress` means an earlier attempt of the same call is still running. It does
  not count as a retry: the call is repeated under the same key for up to 10 minutes (`max_retries`
  0 turns this off), so you get the first result instead of an error. Every error of a POST carries
  the key it was sent under in `e.idempotency_key`: to try again, repeat the same call with that
  key. A new key could run and charge it twice.
  That holds after a `200` as well: a stream that fails or breaks off, and an answer that cannot be
  read, carry the key too.
- `timeout` also covers reading the response body: a connection that is lost or stalls in the middle of a
  response is retried like one that never answered. Streams and result downloads are not retried once
  they have begun.
- `wait` on a create raises the timeout of that call when it would end before the wait does, also over the
  timeout of your own `http_client` (every call sets its own).

## Webhooks

Verify every delivery over the **raw** body before trusting it:

```python
from vber import webhooks, WebhookVerificationError

@app.post("/hooks/vber")
async def hook(request: Request):
    body = await request.body()
    try:
        event = webhooks.verify(body, request.headers)  # secret from VBER_WEBHOOK_SECRET
    except WebhookVerificationError:
        return Response(status_code=400)
    if event.type == "task.succeeded":
        deliver(event.data)  # the full Task snapshot
    return Response(status_code=204)
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`; during a secret
  rotation the header carries one `v1` per active secret, and `secret` may be a list.
- Signatures older than `tolerance` seconds (default 300) are refused, against replays.
- Delivery is at least once and unordered: de-duplicate on `event.id` (the `X-Event-Id` header).
- `webhooks.sign(body, secret, timestamp)` produces a header for testing your own handler.

## Money

Money is a USD decimal string, never a float. Amounts (`cost`, `cost_estimate`, `balance`,
`available`, `min_charge`, limits) have exactly four places (`"1.3955"`); catalogue unit prices
(`PriceItem.price`) have 4 to 9 (`"0.2790924"`) and are never rounded: a charge sums quantity × unit
price and rounds up once to $0.0001. The helpers parse both exactly:

```python
from vber import to_nano_usd, format_usd

total = sum(to_nano_usd(t.cost or "0") for t in client.tasks.list(limit=100))
format_usd(total)  # "12.4310"
format_usd(30 * to_nano_usd("0.2790924"))  # "8.3728": 30 s, rounded up once
```

A price line with `increment` is charged by the started unit: the quantity is rounded up to a multiple of it before the
price applies (`"1"` on `output_second`: every started second). A line with an `output.` condition is charged
per returned file, each rounded by itself. `quote()` does this arithmetic for you.

## Response metadata and unknown fields

Every response model has `.meta` (`request_id`, `cost` from `X-Cost`, `rate_limit`, `concurrency` —
from `X-Concurrency-*` on a synchronous generation response: the `limit` of the pool it counted in and
`remaining`, how many more requests you can start now (the pool's free slots, or fewer when your API
key's own concurrency limit leaves fewer); `None` when the pool is unlimited — `idempotency_key`,
`headers`) and `.to_dict()` with the JSON exactly as received. Fields added to the API after this SDK
version are still readable as attributes.
