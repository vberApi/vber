---
title: Java SDK
description: The official Java client — Java 11+, java.net.http, Maven.
sdk: java
package: ai.vber:vber-sdk
version: 0.4.0
install: Maven dependency ai.vber:vber-sdk:0.4.0
order: 5
---

# Java SDK

`vber-sdk` wraps the whole public API for Java 11+ on `java.net.http`, with Jackson as its only
dependency. The client is immutable and thread-safe: build one and share it. Every error is an
unchecked `VberException`. 繁體中文版：[`DOCS.zh-TW.md`](DOCS.zh-TW.md).

## Install

```xml
<dependency>
  <groupId>ai.vber</groupId>
  <artifactId>vber-sdk</artifactId>
  <version>0.4.0</version>
</dependency>
```

Gradle: `implementation("ai.vber:vber-sdk:0.4.0")`.

The model IDs in the samples are examples; the [models page](https://www.vber.ai/models) lists the ones on sale.

## Configure

```java
VberClient client = VberClient.builder()
        .timeout(Duration.ofMinutes(2))
        .maxRetries(3)
        .build();
```

Everything lives in five packages; `WaitOptions` is a nested class of `Resources`:

```java
import ai.vber.sdk.*;                               // VberClient, RequestOptions, FileInput, Stream, BinaryResponse, Page, Webhooks, Money
import ai.vber.sdk.errors.*;                        // VberException, ApiException and its subclasses
import ai.vber.sdk.models.*;                        // ChatCompletion, Task, Quote, Message, Video, WebhookEvent, …
import ai.vber.sdk.params.*;                        // ChatCompletionParams, TaskCreateParams, ModelListParams, …
import ai.vber.sdk.resources.Resources.WaitOptions; // polling options of tasks().run() and tasks().await()
```

`ai.vber.sdk.Stream` has the same simple name as `java.util.stream.Stream`: in a file that uses both,
write one of them with its package.

| Builder method | Default | Meaning |
|---|---|---|
| `apiKey` | `VBER_API_KEY` | Your key (`sk-vb-…`). `anonymous()` reads the public catalogue without one. |
| `baseUrl` | `VBER_BASE_URL`, then `https://api.vber.ai` | API origin; a trailing `/v1` is accepted. |
| `timeout` | 10 min | One attempt, the reading of its body included; streams and downloads until their headers arrive. An attempt that sends `Prefer: wait` gets at least 15 seconds more than that wait. |
| `maxRetries` | 2 | Retries after connection errors, timeouts, `429` and `503`; `0` also turns off the wait for a request still running. |
| `maxRetryDelay` | 60 s | Longest `Retry-After` waited out automatically; a longer one is thrown at once. |
| `header` | — | Extra header on every API request (never sent to result downloads). |
| `httpClient` | redirects off | Your own `java.net.http.HttpClient` (keep `Redirect.NEVER`). |
| `webhookSecret` | `VBER_WEBHOOK_SECRET` | Secret(s) for `client.webhooks()`. |

Per-call `RequestOptions`: `idempotencyKey`, `timeout`, `maxRetries`, `header`, and `wait` for task and
video creation. Every call takes them as its last argument, and the overload without them sends
`RequestOptions.NONE`:

```java
Message reply = client.messages().create(MessageParams.of(model, 1024).message("user", "Hello"),
        RequestOptions.builder().idempotencyKey("order-42").timeout(Duration.ofSeconds(30)).build());
```

A result download or a file upload to storage uses only their `timeout` and `maxRetries`: no key and no
header leaves for a host other than the API. Parameter builders have typed setters for the documented members and `put(name,
value)` for anything else, such as model parameters from the model's `input_schema`.

## Chat

```java
ChatCompletion completion = client.chat().completions().create(ChatCompletionParams.of("seed-2-1-turbo")
        .message("system", "You are a concise copywriter.")
        .message("user", "Write a one-line tagline for a documentary about red foxes.")
        .temperature(0.7));
completion.text();
completion.usage().cost(); // "0.0001" — the final charge, 4 decimals
```

Streams are `Iterable` and `AutoCloseable`; the final chunk carries the usage and the charge, and
`finalCompletion()` joins everything into one completion:

```java
try (ChatCompletionStream stream = client.chat().completions().stream(params)) {
    for (ChatCompletionChunk chunk : stream) {
        if (!chunk.choices().isEmpty() && chunk.choices().get(0).delta().content() != null) {
            System.out.print(chunk.choices().get(0).delta().content());
        }
    }
    System.out.println(stream.usage().cost());
}
```

Closing the stream cancels the request; the tokens produced so far are charged. A stream closed
before its end never reads the final chunk, so its `usage()` stays `null` and does not show that charge.
An error after output started is thrown from the loop as a typed exception.

### Files in messages

`chatInputs()` of the model detail lists the kinds of file a model reads in its messages: `image`, `audio`,
`video`, `document`. Without it the model reads text only.

```java
ChatCompletion review = client.chat().completions().create(ChatCompletionParams.of(model)
        .messages(List.of(Map.of("role", "user", "content", List.of(
                Map.of("type", "file", "file", Map.of("file_id", file.id()), "cache_control", Map.of("type", "ephemeral")),
                Map.of("type", "video_url", "video_url", Map.of("url", "https://example.com/demo.mp4")),
                Map.of("type", "text", "text", "Does the video follow the brief?"))))));
```

A `file` part takes the `file_id` of an [upload](#files), or `file_data` with a `data:` URI or an HTTPS
URL. `messages` carries documents as `document` blocks and `responses` as `input_file` parts. How many
files a request holds and how large they may be is in `x-chat-files` of `messages` in the model's
`input_schema`; a file outside those limits fails with `input_unprocessable`. `cache_control` caches
the prompt up to and including that part, on models that support it; other models ignore it.
`usage().promptTokensDetails()` has the tokens billed apart: `cached_tokens`, `cache_write_tokens`,
`audio_tokens` and `cached_audio_tokens`.

## Quotes

Every generating resource has `quote()`: the request is validated and priced (`dry_run`), nothing
runs and nothing is charged.

```java
Quote quote = client.tasks().quote(TaskCreateParams.of("seedance-2-5", Map.of("prompt", prompt, "duration", 5)));
quote.costEstimate(); // "1.4071": a conservative estimate, not a cap
quote.chargeBasis();  // "actual_usage": the charge is the price of what the model actually used
```

The quote is not a cap: the final charge follows the actual usage (tokens, images, output
seconds …), usually below the quote, and above it when the model used more than estimated, whether or not the call carries `max_cost_estimate`.

## Estimate limit

Every billable params builder has `maxCostEstimate(String)`, a limit on the cost estimate of the
call in USD (at most 4 decimals). A request whose estimate is above it throws
`MaxCostEstimateExceededException` (402) before any work; a chat sent without `max_tokens` has its
output limit lowered to what it affords (it may end with finish reason `length`). It checks
the estimate only: the charge follows the actual usage and can be above it. Set it on every call an
agent or a batch job makes, so a call whose estimate is higher than expected does not start.

```java
try {
    Task task = client.tasks().run(TaskCreateParams.of("seedance-2-5", Map.of("prompt", prompt, "duration", 10)).maxCostEstimate("3.0000"), null);
} catch (MaxCostEstimateExceededException e) {
    System.out.println(e.getMessage()); // nothing ran, nothing was charged
}
```

`quote()` with `maxCostEstimate` returns the quote of the request sent with it (`quote.maxCostEstimate()`), or throws the
same exception when the estimate is above it.

## Video and other long-running tasks

`tasks().run()` creates the task with `Prefer: wait` (tasks that finish within a minute come back in
the same call), polls with a growing interval otherwise, and returns the succeeded task:

```java
try {
    Task task = client.tasks().run(
            TaskCreateParams.of("seedance-2-5", Map.of("prompt", "A red fox running through snow", "duration", 5)),
            WaitOptions.defaults().maxWait(Duration.ofMinutes(10)));
    task.outputUrls(); // every result URL, main artefact first
} catch (TaskFailedException e) {
    System.out.println(e.code() + " " + e.task().cost()); // "0.0000" when refunded
} catch (WaitTimeoutException e) {
    System.out.println(e.task().status());
}
```

The building blocks:

```java
Task created = client.tasks().create(params.webhookUrl(url), RequestOptions.builder().wait(Duration.ofSeconds(30)).build());
Task done = client.tasks().await(created.id(), WaitOptions.defaults().pollInterval(Duration.ofSeconds(2)));
client.tasks().cancel(created.id());
client.tasks().retrieve(created.id());
```

`run` and `await` take `RequestOptions` as their last argument too: `timeout`, `maxRetries` and headers
apply to every poll, the idempotency key only to the creation.

A poll that fails for a passing reason (the connection, a timeout, `408`, `429`, any `5xx`) does not end
`run()` or `await()`: polling goes on, waiting `Retry-After` up to 30 seconds, until `maxWait` is reached
or 5 minutes have passed without a good answer, when the last poll's exception is thrown. A poll
that stalls is cut at that point too (after 10 seconds at the earliest). Any other error ends the wait at
once. Every exception thrown once the task exists has its id in `taskId()`
(`null` on others) and in its message. The task carries on and is charged once, so await it again
instead of creating another:

```java
Task task;
try {
    task = client.tasks().run(params, null);
} catch (VberException e) {
    if (e.taskId() == null || e instanceof TaskFailedException) {
        throw e; // no task is known to exist, or it has ended
    }
    task = client.tasks().await(e.taskId(), null); // the same task, not a second one
}
```

Download results without handing your key to the CDN:

```java
client.tasks().downloadTo(task, Path.of("fox.mp4"));   // streams to disk
byte[] still = client.tasks().download(task, 1).bytes(); // any result
```

A failed download throws the exception class of its HTTP status (`NotFoundException` for a 404,
`PermissionDeniedException` for a 403) with the message `could not download the file: HTTP <status>
from <host>`: the file host's response body, which can name storage buckets and keys, is left out.
A connection lost midway throws `ConnectionException` and is not retried. `downloadTo()` and `saveTo()`
write a temporary file beside the target and rename it once complete, so a failed download leaves no
partial file and an existing file untouched (through a link, the file it points to; its permissions
stay). A device or a pipe (`/dev/stdout`) is written directly. A target in a directory where no file can be created, but
that can itself be written, is written in place, and a cut download then leaves it partial.

### Results with several files

A 3D model, a layered image or a video with its last frame comes as several files: the result, other
formats, textures, a material, previews. `outputFiles()` lists each of them once, the result first, with what
it is; `downloadAll` saves them all:

```java
for (OutputFile f : task.outputFiles()) {
    System.out.println(f.filename() + " " + f.type() + " " + f.role() + " " + f.format()); // role null: the result itself
}
try {
    List<SavedFile> saved = client.tasks().downloadAll(task, Path.of("out")); // out/<task id>/<filename>
} catch (DownloadException e) {
    System.out.println(e.saved().size() + " saved, " + e.failed().size() + " missing: call it again");
}
```

- Choose by `role`, `format` and `name`, not by position. A role this version does not know is passed on
  as it is.
- Files that refer to each other by name (an OBJ, its MTL and textures; a glTF and its `.bin`) keep the names the
  API gives them, spaces and other letters included, in one directory, so they still find each other. Other files are named after their role, name and
  place: `texture-base-color-1.png`. No two share a name.
- `size()` is in bytes and `contentType()` says what the bytes are: a texture keeps its name, such as `wood.png`, also
  when it holds a JPEG.
- A file already in the directory is kept. When some files fail, the others are still saved and `downloadAll`
  throws `DownloadException` with both lists; the next call fetches only the missing ones.
- An expired link is renewed by reading the task again. Once `outputExpired()` is true the files are gone.
- A video result lists the video first, stills such as the last frame last; `outputUrls()` has the same
  order.

## Queue and cancellation

Your account has a concurrency limit per model category (`text`, `image`, `video`, `audio`,
`3d`, `embedding`), and some models have a limit of their own; every request to a model counts in exactly
one pool. A task over its pool's limit is not refused: it is accepted as `queued` with a queue
position, `queuePosition()` (1 = next to start), and starts in creation order as slots free. Its
price is fixed and its amount authorized when it is created; while it waits it holds no slot.
`onUpdate` sees every state the SDK polls:

```java
Task task = client.tasks().run(params, WaitOptions.defaults()
        .maxWait(Duration.ofMinutes(30))
        .onUpdate(t -> System.out.println("queued".equals(t.status()) ? "queued, position " + t.queuePosition() : t.status())));
```

Only a task that is still `queued` can be canceled: it is free and the authorized amount is released
in full. Once the task has started (`processing`), canceling throws `TaskNotCancellableException`
(409 `task_not_cancellable`) and the task is not affected; it is charged only for what it produces.
A running task can return to `queued` (its place kept) and is then cancelable again, free. A
canceled task carries its `cost`: free when it was canceled while queued, possibly charged when
support stopped it after it started:

```java
if (created.isCancellable()) {
    try {
        client.tasks().cancel(created.id()); // status "canceled", cost "0.0000"
    } catch (TaskNotCancellableException e) {
        // it started in the meantime
    }
}
```

- `queuePosition()` is a place in your own queue, not a time estimate; `queuedAt()` and
  `startedAt()` tell when the task began waiting and when it started.
- A full queue refuses the create with `QueueFullException` (429 `queue_full`): nothing is created
  or charged, and `details()` (`category`, `model`, `queued`, `queue_limit`) names the pool. A task
  that waits longer than the maximum queue time fails with `queue_timeout` and is not charged.
- `maxWait` bounds only your wait: after it, `WaitTimeoutException` carries the last state and the
  task carries on, queued or running.
- Synchronous requests never queue: over the limit they are refused with `RateLimitException`
  (`concurrency_limit_exceeded`). Their responses report the pool: `meta().concurrencyLimit()` is the
  pool's limit, `concurrencyRemaining()` how many more requests you can start now — the pool's free
  slots, or fewer when your API key's own concurrency limit leaves fewer. A refusal by the key's own
  limit names no pool (`details()` has the key's `limit` and `in_use`, no `category`) and sends no
  `X-Concurrency-*` headers. Synchronous requests share the pool with your tasks, so heavy synchronous
  traffic delays the queued tasks of the same pool.
- `account().retrieve()` lists each pool's limit with what is in use and queued. A model listed in
  `concurrency().models()` has a pool of its own; every other model counts in its category's pool.

## Lists and pagination

```java
Page<Task> page = client.tasks().list(new TaskListParams().status("succeeded").limit(50));
page.data(); // this page; hasNextPage(), nextPage()
for (Task t : page) {
    // every task, fetching the next pages lazily
}
```

## Images, embeddings, audio

```java
ImagesResponse images = client.images().generate(ImageGenerateParams.of("seedream-5-5", "A red fox in fresh snow").size("1024x1024"));
images.data().get(0).url();

client.images().edit(ImageEditParams.of(model, "Snowy pine forest background").image(FileInput.of(Path.of("fox.png"))));
client.images().edit(ImageEditParams.of(model, "Snowy pine forest background").image(FileInput.of(pngBytes, "fox.png", "image/png")));
// image / mask: URL strings go as JSON, FileInput values as multipart

EmbeddingsResponse vectors = client.embeddings().create(EmbeddingParams.of(model, List.of("red fox", "arctic fox")));

try (BinaryResponse speech = client.audio().speech().create(SpeechParams.of(model, "Red foxes hunt by sound.", voice))) {
    speech.meta().cost(); // charge from X-Cost
    speech.saveTo(Path.of("fox.mp3"));
}

TranscriptionResponse text = client.audio().transcriptions().create(TranscriptionParams.of(model, FileInput.of(Path.of("clip.mp3"))));
```

`FileInput.of(path)` reads a local file and guesses its content type from the extension.
`FileInput.of(bytes, filename, contentType)` takes bytes already in memory, such as an upload your own
server received; a `null` content type is guessed from the filename.

A model that returns more than its result says what each file is: the base and the layers of a
layered image carry `role` (`base`, `layer`), `index` (a layer's place in the stack, `0` at the
bottom), `name`, `description` and `box` (`[left, top, right, bottom]` in pixels on the base) on each
image, and a task lists every file it produced in `output.outputs` with the same fields. Pick files
by `role`, not by position; the fields are optional. The Images guide in the
[documentation](https://www.vber.ai/docs) has an example.

## Files

```java
FileObject file = client.files().upload(FileInput.of(Path.of("first-frame.png")));
client.tasks().run(TaskCreateParams.of("seedance-2-5", Map.of("prompt", prompt, "image_url", file.url())), null);
```

The SDK registers the file with its SHA-256, uploads the bytes to the pre-signed URL (without your
key) and waits until the file is `ready`. Bytes in memory upload the same way, with
`FileInput.of(bytes, filename, contentType)`; an upload needs a content type.

A URL parameter also takes the address of a file you host. It is read when the request runs, so it must
stay publicly reachable, without a sign-in, until the request has finished; a task can wait in the
queue first. A file that cannot be read, or that the model does not take, fails with
`InputUnprocessableException` and the reason in its message; a task that was already created fails with the code
`input_unprocessable`. An uploaded file avoids both: it stays readable until it expires, and its type and
size are checked before you use it. The types and size a parameter takes are in its `x-file` in the
model's `input_schema`. The Files guide in the
[documentation](https://www.vber.ai/docs) has the size limits.

## Asset library

Files uploaded with `FileUploadParams.library()` (`purpose: "library"`) stay in the account's asset
library until you delete them (one-off inputs expire after a day). The library is deduplicated by
SHA-256: uploading bytes it already holds returns the existing file and sends nothing. A library file
is usable as an input by its id (`file_…`) wherever a URL is accepted. `list` filters by folder, type,
tag and name; `update` renames, moves and re-tags; `delete` frees the space; `downloadContent` fetches
the bytes; `usage` reports the quota (`bytesUsed()` of `bytesLimit()`) with the folders.

**The library is opened once.** Nothing can be added to the asset library before the account has
opened it: in the console under Library, or with `client.files().enable()`. Opening is free and done once per
account, and the platform may require the account to have paid a total amount first (`minPaid()`;
`"0.0000"` means there is no condition). `usage` says where the account stands: `enabled()`, and
while the library is not open `minPaid()`, `paid()` and `eligible()` (whether opening it would succeed now).
Before that amount is reached, opening fails with a `BadRequestException` (`invalid_parameter`) whose message
names both amounts, and a library upload fails with `invalid_parameter` on `purpose`. `upload`
never opens the library for you.

```java
FileUsage library = client.files().usage();
if (!library.enabled()) {
    if (library.eligible()) {
        client.files().enable(); // once per account, free
    } else {
        System.out.println("opens at " + library.minPaid() + " paid in total; " + library.paid() + " so far");
    }
}
```

```java
FileObject ref = client.files().upload(FileInput.of(Path.of("fox.png")),
        FileUploadParams.library().folder("characters/fox").tags(List.of("reference")));
client.tasks().run(TaskCreateParams.of("seedance-2-5", Map.of("prompt", prompt, "image_url", ref.id())), null);

for (FileObject f : client.files().list(new FileListParams().folder("characters/fox"))) {
    System.out.println(f.filename() + " " + f.size());
}
FileUsage usage = client.files().usage();
System.out.println(usage.bytesUsed() + " / " + usage.bytesLimit());
```

`expiresAt()` is `null` for a library file.

## Account and models

```java
Account account = client.account().retrieve();
account.available();
account.concurrency().categories(); // per category: limit() (null: unlimited), inUse(), queued()
account.concurrency().models();     // models with a pool of their own

ModelList models = client.models().list(new ModelListParams().modality("video"));
ModelDetail detail = client.models().retrieve("seedance-2-5"); // inputSchema(), outputSchema(), pricing()
```

A model being retired has `status()` `"deprecated"` and keeps working. `retiresAt()` (Unix seconds; `null` when no
end time is set) is when it stops: from then on it leaves the list and calls to it fail with
`model_retired` for 90 days, then with `model_not_found`. `replacement()` is the ID of the model to move to, when one is named.

A model with `status()` `"preview"` is one your account may call before it is on sale: it is never in the list, only
its detail has that status, and its parameters and prices may still change. To an account that may
not call it the name does not exist (`model_not_found`).

## Compatibility surfaces

OpenAI Videos, Anthropic Messages and OpenAI Responses are available too, for code that already speaks them:

```java
Video video = client.videos().create(VideoCreateParams.of("seedance-2-5").prompt(prompt).seconds("5"),
        RequestOptions.builder().wait(Duration.ofSeconds(30)).build());
byte[] mp4 = client.videos().downloadContent(video.id(), null).bytes(); // or "thumbnail"

Message message = client.messages().create(MessageParams.of(model, 1024).message("user", "Hello"));
try (Stream<StreamEvent> events = client.messages().stream(MessageParams.of(model, 1024).message("user", "Hello"))) {
    for (StreamEvent e : events) {
        System.out.println(e.type());
    }
}

Response response = client.responses().create(ResponseParams.of(model, "Write a tagline."));
response.outputText();
```

## Errors

API errors are `ApiException` (`status()`, `type()`, `code()`, `param()`, `requestId()`,
`retryAfter()`, `details()`), in the class of the error code:

| Class | HTTP | Codes |
|---|---|---|
| `BadRequestException` | 400 | `invalid_parameter`, `missing_parameter`, `unsupported_parameter`, `invalid_json` |
| `AuthenticationException` | 401 | `invalid_api_key`, `revoked_api_key` |
| `BillingException` | 402 | `insufficient_balance`, `spend_limit_exceeded`, `account_restricted` |
| `MaxCostEstimateExceededException` | 402 | `max_cost_estimate_exceeded` |
| `PermissionDeniedException` | 403 | `account_suspended`, `ip_not_allowed`, `scope_not_allowed` |
| `NotFoundException` | 404 | `model_not_found`, `resource_not_found` |
| `ModelRetiredException` | 404 | `model_retired` |
| `ConflictException` | 409 | `request_in_progress` |
| `TaskNotCancellableException` | 409 | `task_not_cancellable` |
| `IdempotencyKeyReusedException` | 422 | `idempotency_key_reused` |
| `ContentRejectedException` | 422 | `content_rejected` |
| `InputUnprocessableException` | 422 | `input_unprocessable` |
| `RateLimitException` | 429 | `concurrency_limit_exceeded`, `rate_limit_exceeded`, `rejection_rate_exceeded` |
| `QueueFullException` | 429 | `queue_full` |
| `InternalServerException` | 500 | `internal_error` |
| `GenerationFailedException` | 502 | `generation_failed` |
| `ServiceUnavailableException` | 503 | `service_unavailable` |
| `GatewayTimeoutException` | 504 | `timeout` |

`MaxCostEstimateExceededException` extends `BillingException`, the 422 classes `UnprocessableEntityException`,
the 5xx classes `ServerException`. Transport
failures are `ConnectionException` and `ApiTimeoutException` (which extends it), also when the
connection is lost while a body or a stream is being read; everything extends `VberException`.

`TaskNotCancellableException` extends `ConflictException` and `QueueFullException` extends
`RateLimitException`. `queue_timeout` is never thrown by a call: it is the `code()` of the
`TaskFailedException` of a task that waited longer than the maximum queue time (not charged).

```java
try {
    client.tasks().create(params);
} catch (QueueFullException e) {
    System.out.println(e.details().get("queued") + " tasks already queued; retry after " + e.retryAfter());
} catch (ApiException e) {
    log.warn("{} {} ({})", e.code(), e.getMessage(), e.requestId()); // quote the request id to support
}
```

A model that was on sale and was retired within the last 90 days answers `model_retired` instead of
`model_not_found`. `ModelRetiredException` extends `NotFoundException`, so a handler for a missing model still catches it; it is
never retried and nothing is charged. `retiredAt()` is when the model was retired (Unix seconds) and `replacement()`
the ID of the model to use instead: `null` when none is named or it is no longer on sale. After 90 days the ID
answers `model_not_found` like any unknown name. A replacement can take different input and has its own
price: read its model detail before switching.

```java
try {
    client.tasks().create(params);
} catch (ModelRetiredException e) {
    // retiredAt() is Unix seconds; replacement() is null when no model is named
    System.out.println("retired at " + e.retiredAt() + "; switch to " + e.replacement());
}
```

## Retries and idempotency

Connection errors, timeouts, `429` and `503` are retried with exponential
backoff, waiting exactly `Retry-After` when sent (a longer one than `maxRetryDelay` is thrown at
once). Never retried: `409 task_not_cancellable`, and a `429 concurrency_limit_exceeded` whose
`details().get("limit")` is `0` (the model is not available to your account, or your API key's own
concurrency limit is 0). Every POST carries an `Idempotency-Key` (`sdk-<uuid>`), the same on every
retry; set `idempotencyKey` to make a request safe to repeat across processes (keys are kept for 24
hours). A connection lost while a JSON answer is being read is retried the same way; a stream or a
download that has started is not.

A `409 request_in_progress` means an earlier attempt of the same call is still running. It does not
count as a retry: the call is repeated under the same key for up to 10 minutes (`maxRetries` 0 turns
this off), so you get the first result instead of an error. Every error of a POST carries the key it
was sent under in `idempotencyKey()`: to try again, repeat the same call with that key. A new key
could run and charge it twice.
That holds after a `200` as well: a stream that fails or breaks off, and an answer that cannot be
read, carry the key too.

## Webhooks

Verify every delivery over the **raw** body before trusting it:

```java
WebhookEvent event;
try {
    event = client.webhooks().verify(rawBody, headers); // rawBody: byte[] or String; headers: Map<String, String or List<String>>
} catch (WebhookVerificationException e) {
    return 400;
}
if ("task.succeeded".equals(event.type())) {
    deliver(Webhooks.task(event)); // the full task snapshot
}
```

- `rawBody` is the body exactly as received, as a `byte[]` or a `String` (encoded as UTF-8 to check the
  signature); never JSON your framework parsed and serialized again. `headers` is the request's
  headers in any case, each value a `String` or a `List<String>`.
- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`; during a rotation the
  header carries one `v1` per active secret, and several secrets may be configured.
- Signatures older than five minutes are refused, against replays
  (`Webhooks.verify(body, header, secrets, tolerance, now)` sets another tolerance).
- Delivery is at least once and unordered: de-duplicate on `event.id()` (the `X-Event-Id` header).
- `Webhooks.sign(body, secret, Instant.now())` produces a header for testing your own handler; `body` is a `byte[]` or a
  `String`.

## Money

Money is a USD decimal string, never a float. Amounts (`cost`, `cost_estimate`, `balance`,
`available`, `min_charge`, limits) have exactly four places (`"1.3955"`); catalogue unit prices
(`PriceItem.price()`) have 4 to 9 (`"0.2790924"`) and are never rounded: a charge sums quantity × unit
price and rounds up once to $0.0001. The helpers parse both exactly:

```java
long total = 0;
for (Task t : page.data()) {
    total += Money.toNanoUsd(t.cost() == null ? "0" : t.cost());
}
Money.formatUsd(total); // "12.4310"
Money.formatUsd(30 * Money.toNanoUsd("0.2790924")); // "8.3728": 30 s, rounded up once
```

A price line with `increment()` is charged by the started unit: the quantity is rounded up to a multiple of it before the
price applies (`"1"` on `output_second`: every started second). A line with an `output.` condition is charged
per returned file, each rounded by itself. `quote()` does this arithmetic for you.

## Response metadata and unknown fields

Every response has `meta()` (`requestId()`, `cost()` from `X-Cost`, rate-limit values,
`concurrencyLimit()` and `concurrencyRemaining()` — from `X-Concurrency-*` on a synchronous generation
response: the limit of the pool it counted in and how many more requests you can start now (the pool's
free slots, or fewer when your API key's own concurrency limit leaves fewer); null when the pool is
unlimited — `idempotencyKey()`, `headers()`). Fields added to the API after this SDK version are
readable through `extra()` and `get(name)`.
