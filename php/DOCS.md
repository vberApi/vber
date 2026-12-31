---
title: PHP SDK
description: The official PHP client — PSR-18 compatible, PHP 8.1+, Composer.
sdk: php
package: vber/sdk
version: 0.4.0
install: composer require vber/sdk
order: 4
---

# PHP SDK

`vber/sdk` wraps the whole public API for PHP 8.1+ on top of any PSR-18 HTTP client and PSR-17
factories. Responses are read-only objects: read fields as properties (`$task->status`) or array
keys (`$task['status']`). 繁體中文版：[`DOCS.zh-TW.md`](DOCS.zh-TW.md).

## Install

```sh
composer require vber/sdk symfony/http-client nyholm/psr7
```

With Symfony HttpClient (or Guzzle) installed the client configures it itself — timeouts on,
redirects off. Any other PSR-18 client is found through `php-http/discovery`, or passed explicitly.
With none installed and none passed, `new Vber\Client()` throws a `VberException` that names the
command above.

The model IDs in the samples are examples; the [models page](https://www.vber.ai/models) lists the ones on sale.

## Configure

```php
$client = new Vber\Client([
    'timeout' => 120,     // seconds, for the client the SDK builds
    'max_retries' => 3,
]);
```

| Option | Default | Meaning |
|---|---|---|
| `api_key` | `VBER_API_KEY` | Your key (`sk-vb-…`). Pass `null` to read the public catalogue anonymously. |
| `base_url` | `VBER_BASE_URL`, then `https://api.vber.ai` | API origin; a trailing `/v1` is accepted. |
| `timeout` | `600` | Seconds, applied to each attempt of the Symfony or Guzzle client the SDK creates: with Symfony the longest silence, before the response and while its body is read (streams and downloads included); with Guzzle the whole transfer. An attempt that sends `Prefer: wait` gets at least 15 seconds more than that wait. Per client only: there is no per-call timeout. |
| `max_retries` | `2` | Retries after connection errors, timeouts, `429` and `503`; `0` also turns off the wait for a request still running. |
| `max_retry_delay` | `60` | Longest `Retry-After` waited out automatically; a longer one is thrown at once. |
| `default_headers` | — | Extra headers on every API request (never sent to result downloads). |
| `http_client` | auto | Any `Psr\Http\Client\ClientInterface`. Configure it **not** to follow redirects. The SDK cannot change its timeout, so a `Prefer: wait` sent through it asks for at most 20 seconds, unless `http_client_timeout` says more. |
| `http_client_timeout` | — | Seconds: the timeout of your `http_client` (`0`: none). A `Prefer: wait` then stays 15 seconds under it: 75 or more (or `0`) lets `tasks->run()` ask the API to wait the full 60 seconds. |
| `request_factory`, `stream_factory` | auto | PSR-17 factories. |
| `webhook_secret` | `VBER_WEBHOOK_SECRET` | Secret(s) for `$client->webhooks`. |

Every method takes its parameters as an array (unknown members, such as model parameters from the
model's `input_schema`, are sent as they are) and an optional `$options` array:
`idempotency_key`, `max_retries`, `headers`, and `wait` on task and video creation. `$options` is
always the last argument, after any others a method takes, as in `tasks->run($params, $wait, $options)`,
`tasks->wait($id, $wait, $options)`, `files->upload($file, $waitReady, $readyTimeout, $options)`,
`models->retrieve($id, $params, $options)` and `videos->downloadContent($id, $variant, $options)`.

## Chat

```php
$completion = $client->chat->completions->create([
    'model' => 'seed-2-1-turbo',
    'messages' => [
        ['role' => 'system', 'content' => 'You are a concise copywriter.'],
        ['role' => 'user', 'content' => 'Write a one-line tagline for a documentary about red foxes.'],
    ],
]);
$completion->text();
$completion->usage->cost; // "0.0001" — the final charge, 4 decimals
```

Stream with `stream()`; the final chunk carries the usage and the charge, `finalCompletion()` joins
everything into one completion and `text()` yields only the text:

```php
$stream = $client->chat->completions->stream(['model' => 'seed-2-1-turbo', 'messages' => $messages]);
foreach ($stream->text() as $delta) {
    echo $delta;
}
echo $stream->usage['cost'];
```

`$stream->close()` cancels the request; the tokens produced so far are charged. Streaming needs a
client that streams response bodies (Symfony HttpClient does; Guzzle buffers by default).

### Files in messages

`chat_inputs` of the model detail lists the kinds of file a model reads in its messages: `image`, `audio`,
`video`, `document`. Without it the model reads text only.

```php
$review = $client->chat->completions->create([
    'model' => $model,
    'messages' => [['role' => 'user', 'content' => [
        ['type' => 'file', 'file' => ['file_id' => $file->id], 'cache_control' => ['type' => 'ephemeral']],
        ['type' => 'video_url', 'video_url' => ['url' => 'https://example.com/demo.mp4']],
        ['type' => 'text', 'text' => 'Does the video follow the brief?'],
    ]]],
]);
```

A `file` part takes the `file_id` of an [upload](#files), or `file_data` with a `data:` URI or an HTTPS
URL. `messages` carries documents as `document` blocks and `responses` as `input_file` parts. How many
files a request holds and how large they may be is in `x-chat-files` of `messages` in the model's
`input_schema`; a file outside those limits fails with `input_unprocessable`. `cache_control` caches
the prompt up to and including that part, on models that support it; other models ignore it.
`usage->prompt_tokens_details` has the tokens billed apart: `cached_tokens`, `cache_write_tokens`,
`audio_tokens` and `cached_audio_tokens`.

## Quotes

Every generating resource has `quote()`: the request is validated and priced (`dry_run`), nothing
runs and nothing is charged.

```php
$quote = $client->tasks->quote(['model' => 'seedance-2-5', 'input' => ['prompt' => $prompt, 'duration' => 5]]);
$quote->cost_estimate; // "1.4071": a conservative estimate, not a cap
$quote->charge_basis;  // "actual_usage": the charge is the price of what the model actually used
```

The quote is not a cap: the final charge follows the actual usage (tokens, images, output
seconds …), usually below the quote, and above it when the model used more than estimated, whether or not the call carries `max_cost_estimate`.

## Estimate limit

Every billable call takes `max_cost_estimate`, a limit on its cost estimate in USD (a string with at
most 4 decimals). A request whose estimate is above it throws `MaxCostEstimateExceededException`
(402) before any work; a chat sent without `max_tokens` has its output limit lowered to what it affords (it may end with finish reason `length`). It checks the estimate only: the charge
follows the actual usage and can be above it. Set it on every call an agent or a batch job makes, so
a call whose estimate is higher than expected does not start.

```php
try {
    $task = $client->tasks->run(['model' => 'seedance-2-5', 'input' => ['prompt' => $prompt, 'duration' => 10], 'max_cost_estimate' => '3.0000']);
} catch (\Vber\Exception\MaxCostEstimateExceededException $e) {
    echo $e->getMessage(); // nothing ran, nothing was charged
}
```

`quote()` with `max_cost_estimate` returns the quote of the request sent with it (`$quote->max_cost_estimate`), or throws the
same exception when the estimate is above it.

## Video and other long-running tasks

`tasks->run()` creates the task with `Prefer: wait` (tasks that finish within a minute come back in
the same call), polls with a growing interval otherwise, and returns the succeeded task:

```php
use Vber\Exception\TaskFailedException;
use Vber\Exception\WaitTimeoutException;

try {
    $task = $client->tasks->run(
        ['model' => 'seedance-2-5', 'input' => ['prompt' => 'A red fox running through snow', 'duration' => 5]],
        ['max_wait' => 600],
    );
    $task->outputUrls(); // every result URL, main artefact first
} catch (TaskFailedException $e) {
    echo $e->errorCode, ' ', $e->task->cost; // "0.0000" when refunded
} catch (WaitTimeoutException $e) {
    echo $e->task->status;
}
```

The building blocks:

```php
$created = $client->tasks->create(['model' => $model, 'input' => $input, 'webhook_url' => $url], ['wait' => 30]);
$done = $client->tasks->wait($created->id, ['max_wait' => 300, 'poll_interval' => 2]);
$client->tasks->cancel($created->id);
$client->tasks->retrieve($created->id);
```

A poll that fails for a passing reason (the connection, a timeout, `408`, `429`, any `5xx`) does not end
`run()` or `wait()`: polling goes on, waiting `Retry-After` up to 30 seconds, until `max_wait` is reached
or 5 minutes have passed without a good answer, when the last poll's exception is thrown. A poll
that stalls is cut at that point too (after 10 seconds at the earliest). Any other error ends the wait at
once. Every exception thrown once the task exists has its id in `taskId` (`null`
on others) and in its message. The task carries on and is charged once, so wait for it again instead
of creating another:

```php
try {
    $task = $client->tasks->run(['model' => $model, 'input' => $input]);
} catch (Vber\Exception\VberException $e) {
    if ($e->taskId === null || $e instanceof Vber\Exception\TaskFailedException) {
        throw $e; // no task is known to exist, or it has ended
    }
    $task = $client->tasks->wait($e->taskId); // the same task, not a second one
}
```

Download results without handing your key to the CDN:

```php
$client->tasks->downloadTo($task, 'fox.mp4');          // streams to disk
$bytes = $client->tasks->download($task, 1)->contents(); // any result, in memory
```

A failed download throws the exception of its HTTP status (`NotFoundException` for a 404, and so on)
with the message `could not download the file: HTTP <status> from <host>`; the storage host's error
body is left out. A connection lost or stalled midway throws `ConnectionException` or
`TimeoutException` and is not retried. `downloadTo()` and `saveTo()` write a temporary file beside the
target and rename it once complete, so a failed download leaves no partial file and an existing file
untouched. A target in a directory where no file can be created, but
that can itself be written, is written in place, and a cut download then leaves it partial.
Guzzle reads a whole response before returning it: with Guzzle, the file is first read into a
temporary stream, and a connection lost midway is retried from the start, like one lost before the
headers.

### Results with several files

A 3D model, a layered image or a video with its last frame comes as several files: the result, other
formats, textures, a material, previews. `outputFiles()` lists each of them once, the result first, with what
it is; `downloadAll` saves them all:

```php
use Vber\Exception\DownloadException;

foreach ($task->outputFiles() as $f) {
    echo "$f->filename $f->type $f->role $f->format $f->name\n"; // no role: the result itself
}
try {
    $saved = $client->tasks->downloadAll($task, 'out'); // out/<task id>/<filename>
} catch (DownloadException $e) {
    echo count($e->saved), ' saved, ', count($e->failed), " missing: call it again\n";
}
```

- Choose by `role`, `format` and `name`, not by position. A role this version does not know is passed on
  as it is.
- Files that refer to each other by name (an OBJ, its MTL and textures; a glTF and its `.bin`) keep the names the
  API gives them, spaces and other letters included, in one directory, so they still find each other. Other files are named after their role, name and
  place: `texture-base-color-1.png`. No two share a name.
- `size` is in bytes and `content_type` says what the bytes are: a texture keeps its name, such as `wood.png`, also
  when it holds a JPEG.
- A file already in the directory is kept. When some files fail, the others are still saved and `downloadAll`
  throws `DownloadException` with both lists; the next call fetches only the missing ones.
- An expired link is renewed by reading the task again. Once `output_expired` is true the files are gone.
- A video result lists the video first, stills such as the last frame last; `outputUrls()` has the same
  order.

## Queue and cancellation

Your account has a concurrency limit per model category (`text`, `image`, `video`, `audio`,
`3d`, `embedding`), and some models have a limit of their own; every request to a model counts in exactly
one pool. A task over its pool's limit is not refused: it is accepted as `queued` with a queue
position, `queue_position` (1 = next to start), and starts in creation order as slots free. Its
price is fixed and its amount authorized when it is created; while it waits it holds no slot.
`on_update` sees every state the SDK polls:

```php
$task = $client->tasks->run(
    ['model' => 'seedance-2-5', 'input' => ['prompt' => 'A red fox running through snow']],
    ['max_wait' => 1800, 'on_update' => function (Vber\Object\Task $t): void {
        echo $t->status === 'queued' ? "queued, position {$t->queue_position}\n" : "{$t->status}\n";
    }],
);
```

Only a task that is still `queued` can be canceled: it is free and the authorized amount is released
in full. Once the task has started (`processing`), canceling throws `TaskNotCancellableException`
(409 `task_not_cancellable`) and the task is not affected; it is charged only for what it produces.
A running task can return to `queued` (its place kept) and is then cancelable again, free. A
canceled task carries its `cost`: free when it was canceled while queued, possibly charged when
support stopped it after it started:

```php
if ($created->isCancellable()) {
    try {
        $client->tasks->cancel($created->id); // status "canceled", cost "0.0000"
    } catch (Vber\Exception\TaskNotCancellableException $e) {
        // it started in the meantime
    }
}
```

- `queue_position` is a place in your own queue, not a time estimate; `queued_at` and `started_at`
  tell when the task began waiting and when it started.
- A full queue refuses the create with `QueueFullException` (429 `queue_full`): nothing is created
  or charged, and `details` (`category`, `model`, `queued`, `queue_limit`) names the pool. A task
  that waits longer than the maximum queue time fails with `queue_timeout` and is not charged.
- `max_wait` bounds only your wait: after it, `WaitTimeoutException` carries the last state and the
  task carries on, queued or running.
- Synchronous requests never queue: over the limit they are refused with `RateLimitException`
  (`concurrency_limit_exceeded`). Their responses report the pool in `meta()->concurrency`: `limit` is
  the pool's limit, `remaining` how many more requests you can start now — the pool's free slots, or
  fewer when your API key's own concurrency limit leaves fewer. A refusal by the key's own limit names
  no pool (`details` has the key's `limit` and `in_use`, no `category`) and sends no `X-Concurrency-*`
  headers. Synchronous requests share the pool with your tasks, so heavy synchronous traffic delays
  the queued tasks of the same pool.
- `account->retrieve()` lists each pool's limit with what is in use and queued. A model listed in
  `concurrency->models` has a pool of its own; every other model counts in its category's pool.

## Lists and pagination

```php
$page = $client->tasks->list(['status' => 'succeeded', 'limit' => 50]);
$page->data;           // this page; $page->hasNextPage(), $page->nextPage()
foreach ($page as $task) {
    // every task, fetching the next pages lazily
}
```

## Images, embeddings, audio

```php
use Vber\FileInput;

$images = $client->images->generate(['model' => 'seedream-5-5', 'prompt' => 'A red fox in fresh snow', 'size' => '1024x1024']);
$images->data[0]->url;

$edited = $client->images->edit(['model' => $model, 'prompt' => 'Snowy pine forest background', 'image' => FileInput::fromPath('fox.png')]);
// image / mask: URL strings go as JSON, FileInput values as multipart

$vectors = $client->embeddings->create(['model' => $model, 'input' => ['red fox', 'arctic fox']]);

$speech = $client->audio->speech->create(['model' => $model, 'input' => 'Red foxes hunt by sound.', 'voice' => $voice]);
$speech->meta()->cost; // charge from X-Cost
$speech->saveTo('fox.mp3');

$text = $client->audio->transcriptions->create(['model' => $model, 'file' => FileInput::fromPath('clip.mp3')]);
```

A model that returns more than its result says what each file is: the base and the layers of a
layered image carry `role` (`base`, `layer`), `index` (a layer's place in the stack, `0` at the
bottom), `name`, `description` and `box` (`[left, top, right, bottom]` in pixels on the base) on each
image, and a task lists every file it produced in `output.outputs` with the same fields. Pick files
by `role`, not by position; the fields are optional. The Images guide in the
[documentation](https://www.vber.ai/docs) has an example.

## Files

```php
use Vber\FileInput;

$file = $client->files->upload(FileInput::fromPath('first-frame.png'));
$client->tasks->run(['model' => 'seedance-2-5', 'input' => ['prompt' => $prompt, 'image_url' => $file->url]]);
```

The SDK registers the file with its SHA-256, uploads the bytes to the pre-signed URL (without your
key) and waits until the file is `ready`.

A URL parameter also takes the address of a file you host. It is read when the request runs, so it must
stay publicly reachable, without a sign-in, until the request has finished; a task can wait in the
queue first. A file that cannot be read, or that the model does not take, fails with
`InputUnprocessableException` and the reason in its message; a task that was already created fails with the code
`input_unprocessable`. An uploaded file avoids both: it stays readable until it expires, and its type and
size are checked before you use it. The types and size a parameter takes are in its `x-file` in the
model's `input_schema`. The Files guide in the
[documentation](https://www.vber.ai/docs) has the size limits.

## Asset library

Files uploaded with `purpose` `"library"` stay in the account's asset library until you delete them
(one-off inputs expire after a day). The library is deduplicated by SHA-256: uploading bytes it
already holds returns the existing file and sends nothing. A library file is usable as an input by
its id (`file_…`) wherever a URL is accepted. `files->list` filters by folder, type, tag and name;
`files->update` renames, moves and re-tags; `files->delete` frees the space;
`files->downloadContent` fetches the bytes; `files->usage` reports the quota (`bytes_used` of
`bytes_limit`) with the folders.

**The library is opened once.** Nothing can be added to the asset library before the account has
opened it: in the console under Library, or with `$client->files->enable()`. Opening is free and done once per
account, and the platform may require the account to have paid a total amount first (`min_paid`;
`"0.0000"` means there is no condition). `files->usage` says where the account stands: `enabled`, and
while the library is not open `min_paid`, `paid` and `eligible` (whether opening it would succeed now).
Before that amount is reached, opening fails with a `BadRequestException` (`invalid_parameter`) whose message
names both amounts, and a library upload fails with `invalid_parameter` on `purpose`. `files->upload`
never opens the library for you.

```php
$library = $client->files->usage();
if (!$library->enabled) {
    if ($library->eligible) {
        $client->files->enable(); // once per account, free
    } else {
        echo "opens at {$library->min_paid} paid in total; {$library->paid} so far\n";
    }
}
```

```php
use Vber\FileInput;

$file = $client->files->upload(FileInput::fromPath('fox.png'), options: [
    'purpose' => 'library',
    'folder' => 'characters/fox',
    'tags' => ['reference'],
]);
$client->tasks->run(['model' => 'seedance-2-5', 'input' => ['prompt' => $prompt, 'image_url' => $file->id]]);

foreach ($client->files->list(['folder' => 'characters/fox']) as $item) {
    echo $item->filename, ' ', $item->size, "\n";
}

$usage = $client->files->usage();
echo $usage->bytes_used, ' / ', $usage->bytes_limit, "\n";
```

`purpose`, `folder` and `tags` are given in the `$options` of `files->upload`. In `files->list` and
`files->update`, a `folder` of `''` is the top level.

## Account and models

```php
$account = $client->account->retrieve();
$account->available;
$account->concurrency->categories; // per category: limit, in_use, queued, next_tier
$account->concurrency->models;     // models with a pool of their own

$models = $client->models->list(['modality' => 'video']);
$detail = $client->models->retrieve('seedance-2-5'); // input_schema, output_schema, pricing
```

A model being retired has `status` `"deprecated"` and keeps working. `retires_at` (Unix seconds; `null` when no
end time is set) is when it stops: from then on it leaves the list and calls to it fail with
`model_retired` for 90 days, then with `model_not_found`. `replacement` is the ID of the model to move to, when one is named.

A model with `status` `"preview"` is one your account may call before it is on sale: it is never in the list, only
its detail has that status, and its parameters and prices may still change. To an account that may
not call it the name does not exist (`model_not_found`).

## Compatibility surfaces

OpenAI Videos, Anthropic Messages and OpenAI Responses are available too, for code that already speaks them:

```php
$video = $client->videos->create(['model' => 'seedance-2-5', 'prompt' => $prompt, 'seconds' => '5'], ['wait' => 30]);
$mp4 = $client->videos->downloadContent($video->id);   // or 'thumbnail'

$message = $client->messages->create(['model' => $model, 'max_tokens' => 1024, 'messages' => $messages]);
foreach ($client->messages->stream(['model' => $model, 'max_tokens' => 1024, 'messages' => $messages]) as $event) {
    echo $event->type, PHP_EOL;
}

$response = $client->responses->create(['model' => $model, 'input' => 'Write a tagline.']);
$response->outputText();
```

## Errors

API errors are `Vber\Exception\ApiException` with `status`, `type`, `errorCode`, `param`,
`requestId`, `retryAfter` and `details` (the platform code is `errorCode`: PHP reserves `getCode()`).
The class follows the error code:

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
failures are `ConnectionException` and `TimeoutException` (which extends it), also when the connection
is lost while a body or a stream is being read; everything extends `VberException`.

`TaskNotCancellableException` extends `ConflictException` and `QueueFullException` extends
`RateLimitException`. `queue_timeout` is never thrown by a call: it is the `errorCode` of the
`TaskFailedException` of a task that waited longer than the maximum queue time (not charged).

```php
try {
    $client->tasks->create(['model' => $model, 'input' => $input]);
} catch (Vber\Exception\QueueFullException $e) {
    echo "{$e->details['queued']} tasks already queued; retry in {$e->retryAfter}s or cancel some";
} catch (Vber\Exception\ApiException $e) {
    error_log("{$e->errorCode}: {$e->getMessage()} ({$e->requestId})");
}
```

A model that was on sale and was retired within the last 90 days answers `model_retired` instead of
`model_not_found`. `ModelRetiredException` extends `NotFoundException`, so a handler for a missing model still catches it; it is
never retried and nothing is charged. `retiredAt()` is when the model was retired (Unix seconds) and `replacement()`
the ID of the model to use instead: `null` when none is named or it is no longer on sale. After 90 days the ID
answers `model_not_found` like any unknown name. A replacement can take different input and has its own
price: read its model detail before switching.

```php
try {
    $client->tasks->create(['model' => $model, 'input' => $input]);
} catch (Vber\Exception\ModelRetiredException $e) {
    // retiredAt() is Unix seconds; replacement() is null when no model is named
    echo "$model was retired; switch to " . ($e->replacement() ?? 'another model');
}
```

## Retries and idempotency

Connection errors, timeouts, `429` and `503` are retried with exponential
backoff, waiting exactly `Retry-After` when sent (a longer one than `max_retry_delay` is thrown at
once). Never retried: `409 task_not_cancellable`, and a `429 concurrency_limit_exceeded` whose
`details['limit']` is `0` (the model is not available to your account, or your API key's own
concurrency limit is 0). Every POST carries an `Idempotency-Key` (`sdk-<uuid>`), the same on every
retry; pass `idempotency_key` to make a request safe to repeat across processes (keys are kept for 24
hours). A connection lost while a JSON answer is being read is retried the same way; a stream or a
download that has started is not (with Guzzle, a download is read whole within its attempt, and is).

A `409 request_in_progress` means an earlier attempt of the same call is still running. It does not
count as a retry: the call is repeated under the same key for up to 10 minutes (`max_retries` 0
turns this off), so you get the first result instead of an error. Every error of a POST carries the
key it was sent under in `$e->idempotencyKey`: to try again, repeat the same call with that key. A
new key could run and charge it twice.
That holds after a `200` as well: a stream that fails or breaks off, and an answer that cannot be
read, carry the key too.

## Webhooks

Verify every delivery over the **raw** body before trusting it:

```php
use Vber\Webhooks;
use Vber\Exception\WebhookVerificationException;

$payload = file_get_contents('php://input');
try {
    $event = Webhooks::verifyPayload($payload, $_SERVER['HTTP_X_VBER_SIGNATURE'] ?? ''); // secret: VBER_WEBHOOK_SECRET
} catch (WebhookVerificationException) {
    http_response_code(400);
    exit;
}
if ($event->type === 'task.succeeded') {
    deliver($event->task()); // the full task snapshot
}
http_response_code(204);
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`; during a rotation the
  header carries one `v1` per active secret, and several secrets may be passed.
- Signatures older than `tolerance` seconds (default 300) are refused, against replays.
- Delivery is at least once and unordered: de-duplicate on `$event->id` (the `X-Event-Id` header).
- `Webhooks::sign($payload, $secret, $timestamp)` produces a header for testing your own handler.

## Money

Money is a USD decimal string, never a float. Amounts (`cost`, `cost_estimate`, `balance`,
`available`, `min_charge`, limits) have exactly four places (`"1.3955"`); catalogue unit prices
(`$model->pricing->items[$i]->price`) have 4 to 9 (`"0.2790924"`) and are never rounded: a charge sums quantity × unit
price and rounds up once to $0.0001. The helpers parse both exactly:

```php
use Vber\Money;

$total = array_sum(array_map(fn ($t) => Money::toNanoUsd($t->cost ?? '0'), $page->data));
Money::formatUsd($total); // "12.4310"
Money::formatUsd(30 * Money::toNanoUsd('0.2790924')); // "8.3728": 30 s, rounded up once
```

A price line with `increment` is charged by the started unit: the quantity is rounded up to a multiple of it before the
price applies (`"1"` on `output_second`: every started second). A line with an `output.` condition is charged
per returned file, each rounded by itself. `quote()` does this arithmetic for you.

## Response metadata

Every response object, pages, streams and binary responses included, has `meta()` (`requestId`, `cost` from `X-Cost`, `rateLimit`, `concurrency` —
from `X-Concurrency-*` on a synchronous generation response: the `limit` of the pool it counted in and
`remaining`, how many more requests you can start now (the pool's free slots, or fewer when your API
key's own concurrency limit leaves fewer); null when the pool is unlimited — `idempotencyKey`,
`headers`); JSON response objects also have `toArray()` with the JSON exactly as received.
