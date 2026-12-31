---
title: Go SDK
description: The official Go client — standard library only, context-aware, iterators for pagination.
sdk: go
package: go.vber.ai/sdk
version: 0.4.0
install: go get go.vber.ai/sdk
order: 3
---

# Go SDK

`go.vber.ai/sdk` wraps the whole public API with the standard library only. Every call takes a
`context.Context`; the client is safe for concurrent use. Go 1.23+. 繁體中文版：[`DOCS.zh-TW.md`](DOCS.zh-TW.md).

## Install

```sh
go get go.vber.ai/sdk
```

```go
import vber "go.vber.ai/sdk"
```

The model IDs in the samples are examples; the [models page](https://www.vber.ai/models) lists the ones on sale.

## Configure

```go
client, err := vber.NewClient(
	vber.WithTimeout(2*time.Minute),
	vber.WithMaxRetries(3),
)
```

| Option | Default | Meaning |
|---|---|---|
| `WithAPIKey` | `VBER_API_KEY` | Your key (`sk-vb-…`). `WithAnonymous()` reads the public catalogue without one. |
| `WithBaseURL` | `VBER_BASE_URL`, then `https://api.vber.ai` | API origin; a trailing `/v1` is accepted. |
| `WithTimeout` | 10 min | Bound of one buffered attempt, reading the body included; streams and downloads are bounded by the context. |
| `WithMaxRetries` | 2 | Retries after connection errors, timeouts, `429` and `503`; `0` also turns off the wait for a request still running. |
| `WithMaxRetryDelay` | 60 s | Longest `Retry-After` waited out automatically; a longer one is returned at once. |
| `WithHeader` | — | Extra header on every API request (never sent to result downloads). |
| `WithHTTPClient` | `&http.Client{}` | Your own client (proxies, transports, tests). |
| `WithWebhookSecret` | `VBER_WEBHOOK_SECRET` | Secret(s) for `client.Webhooks`. |

Per-call options: `WithIdempotencyKey`, `WithRequestTimeout`, `WithRetries`, `WithRequestHeader` and
`WithWait` (task and video creation).

Request structs have typed fields for the documented members and `Extra` for anything else — model
parameters from the model's `input_schema`, for example. Use `vber.Ptr(0.2)` for optional numbers.

## Chat

```go
out, err := client.Chat.Completions.New(ctx, vber.ChatCompletionParams{
	Model: "seed-2-1-turbo",
	Messages: []vber.ChatMessage{
		{Role: "system", Content: "You are a concise copywriter."},
		{Role: "user", Content: "Write a one-line tagline for a documentary about red foxes."},
	},
	Temperature: vber.Ptr(0.7),
})
fmt.Println(out.Choices[0].Message.Text())
fmt.Println(out.Usage.Cost) // "0.0001" — the final charge, 4 decimals
```

Streams read like a `bufio.Scanner`; always `Close` them. The final chunk carries the usage and the
charge, and `FinalCompletion` joins everything read into one completion:

```go
stream, err := client.Chat.Completions.NewStreaming(ctx, params)
if err != nil {
	return err
}
defer stream.Close()
for stream.Next() {
	chunk := stream.Current()
	if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != nil {
		fmt.Print(*chunk.Choices[0].Delta.Content)
	}
}
if err := stream.Err(); err != nil { // a typed *APIError when the stream ended with an error event
	return err
}
fmt.Println(stream.Usage.Cost)
```

`Close` also ends a stream early, from any goroutine: `Next` then returns `false` and `Err` stays `nil`.
Canceling the context cancels the request too, and `Err` returns a `*ConnectionError` that wraps the
context's error. Either way the tokens produced so far are charged.

### Files in messages

`ChatInputs` of the model detail lists the kinds of file a model reads in its messages: `image`, `audio`,
`video`, `document`. Without it the model reads text only.

```go
review, err := client.Chat.Completions.New(ctx, vber.ChatCompletionParams{
	Model: model,
	Messages: []vber.ChatMessage{{Role: "user", Content: []map[string]any{
		{"type": "file", "file": map[string]any{"file_id": file.ID}, "cache_control": map[string]any{"type": "ephemeral"}},
		{"type": "video_url", "video_url": map[string]any{"url": "https://example.com/demo.mp4"}},
		{"type": "text", "text": "Does the video follow the brief?"},
	}}},
})
```

A `file` part takes the `file_id` of an [upload](#files), or `file_data` with a `data:` URI or an HTTPS
URL. `messages` carries documents as `document` blocks and `responses` as `input_file` parts. How many
files a request holds and how large they may be is in `x-chat-files` of `messages` in the model's
`input_schema`; a file outside those limits fails with `input_unprocessable`. `cache_control` caches
the prompt up to and including that part, on models that support it; other models ignore it.
`Usage.PromptTokensDetails` has the tokens billed apart: `cached_tokens`, `cache_write_tokens`,
`audio_tokens` and `cached_audio_tokens`.

## Quotes

Every generating service has `Quote`: the request is validated and priced (`dry_run`), nothing runs
and nothing is charged.

```go
q, err := client.Tasks.Quote(ctx, vber.TaskCreateParams{Model: "seedance-2-5", Input: input})
fmt.Println(q.CostEstimate) // "1.4071": a conservative estimate, not a cap
fmt.Println(q.ChargeBasis)  // "actual_usage": the charge is the price of what the model actually used
```

Available on `Chat.Completions`, `Embeddings`, `Images`, `Audio.Speech`, `Tasks`, `Videos`,
`Messages` and `Responses`. The quote is not a cap: the final charge follows the actual usage
(tokens, images, output seconds …), usually below the quote, and above it when the model used more than estimated, whether or not the call carries `max_cost_estimate`.

## Estimate limit

Every billable params struct has `MaxCostEstimate`, a limit on the cost estimate of the call in USD
(a string with at most 4 decimals; empty means no limit). A request whose estimate is above it fails
with `ErrMaxCostEstimateExceeded` (402, also `ErrBilling`) before any work; a chat sent without
`max_tokens` has its output limit lowered to what it affords (it may end with finish reason
`length`). It checks the estimate only: the charge follows the actual usage and can be above it. Set
it on every call an agent or a batch job makes, so a call whose estimate is higher than expected
does not start.

```go
task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{Model: "seedance-2-5", Input: input, MaxCostEstimate: "1.5000"}, vber.WaitOptions{})
if errors.Is(err, vber.ErrMaxCostEstimateExceeded) {
	// nothing ran, nothing was charged
}
```

`Quote` with `MaxCostEstimate` returns the quote of the request sent with it (`q.MaxCostEstimate`), or the same error when
the estimate is above it.

## Video and other long-running tasks

`Tasks.Run` creates the task with `Prefer: wait` (tasks that finish within a minute come back in the
same call), polls with a growing interval otherwise, and returns the succeeded task:

```go
task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{
	Model: "seedance-2-5",
	Input: map[string]any{"prompt": "A red fox running through snow", "duration": 5, "resolution": "720p"},
}, vber.WaitOptions{MaxWait: 10 * time.Minute})

var failed *vber.TaskFailedError
var late *vber.WaitTimeoutError
switch {
case errors.As(err, &failed):
	log.Printf("task %s %s: %s", failed.Task.ID, failed.Task.Status, failed.Code()) // Task.Cost is "0.0000" when refunded
case errors.As(err, &late):
	log.Printf("still %s", late.Task.Status)
case err != nil:
	return err
}
fmt.Println(task.OutputURLs()) // every result URL, main artefact first
```

A failed poll does not end the wait. When the connection drops, a poll times out, or the API answers
`408`, `429` or any 5xx, the SDK keeps polling (after `Retry-After` when sent, at most 30 s) until
`MaxWait`, or until 5 minutes have passed without a good answer; then it returns the error of the last
poll. A poll that stalls is cut at that point too (after 10 seconds at the earliest). Any other answer (`401`, `404` …) ends the wait at once, and so does a `429` whose limit is `0`.

Every error returned once the task exists names it, in its message and in `TaskID` (`*APIError`,
`*ConnectionError`, `*WaitTimeoutError`, `*TaskFailedError`, and `*WaitCanceledError` when the context
ended), and `Run` returns the last state of the task beside it. The task carries on and is charged for
what it produces: wait for it again instead of running, and paying for, a second one:

```go
task, err := client.Tasks.Run(ctx, params, vber.WaitOptions{})
if err != nil && task != nil && !task.Status.Terminal() {
	log.Print(err)                                                  // names the task
	task, err = client.Tasks.Wait(ctx, task.ID, vber.WaitOptions{}) // the same task, not a second one
}
```

The building blocks are available on their own:

```go
created, err := client.Tasks.New(ctx, params, vber.WithWait(30*time.Second))
done, err := client.Tasks.Wait(ctx, created.ID, vber.WaitOptions{PollInterval: 2 * time.Second})
_, err = client.Tasks.Cancel(ctx, created.ID)
one, err := client.Tasks.Get(ctx, created.ID)
```

Download results without handing your key to the CDN:

```go
n, err := client.Tasks.DownloadTo(ctx, task, "fox.mp4") // streams to disk
file, err := client.Tasks.Download(ctx, task, 1)        // any result: a *BinaryResponse; read file.Body, or Bytes()/WriteTo(); Close it
```

`Download`, `Videos.DownloadContent` and `Audio.Speech.New` return a `*vber.BinaryResponse`, not an
`io.Reader`. A failed download from the CDN is an `*APIError` classified by its HTTP status, with the
message `could not download the file: HTTP <status> from <host>`; the storage's error body is not kept.
A download or stream cut off midway is a `*ConnectionError` and is not retried. `DownloadTo` writes a
temporary file beside the target and renames it once complete, so a cut download leaves no partial file
and an existing file as it was. A target in a directory where no file can be created, but
that can itself be written, is written in place, and a cut download then leaves it partial.

Result files expire at `task.ExpiresAt` (7 days by default).

### Results with several files

A 3D model, a layered image or a video with its last frame comes as several files: the result, other
formats, textures, a material, previews. `OutputFiles` lists each of them once, the result first, with what
it is; `DownloadAll` saves them all:

```go
for _, f := range task.OutputFiles() {
	fmt.Println(f.Filename, f.Type, f.Role, f.Format, f.Name) // no Role: the result itself
}
saved, err := client.Tasks.DownloadAll(ctx, task, "out") // out/<task id>/<filename>
var missing *vber.DownloadError
if errors.As(err, &missing) {
	fmt.Println(len(missing.Saved), "saved,", len(missing.Failed), "missing: call it again")
}
```

- Choose by `role`, `format` and `name`, not by position. A role this version does not know is passed on
  as it is.
- Files that refer to each other by name (an OBJ, its MTL and textures; a glTF and its `.bin`) keep the names the
  API gives them, spaces and other letters included, in one directory, so they still find each other. Other files are named after their role, name and
  place: `texture-base-color-1.png`. No two share a name.
- `Size` is in bytes and `ContentType` says what the bytes are: a texture keeps its name, such as `wood.png`, also
  when it holds a JPEG.
- A file already in the directory is kept. When some files fail, the others are still saved and `DownloadAll`
  returns `*DownloadError` with both lists; the next call fetches only the missing ones.
- An expired link is renewed by reading the task again. Once `OutputExpired` is true the files are gone.
- A video result lists the video first, stills such as the last frame last; `OutputURLs` has the same
  order.

## Queue and cancellation

Your account has a concurrency limit per model category (`text`, `image`, `video`, `audio`,
`3d`, `embedding`), and some models have a limit of their own; every request to a model counts in exactly
one pool. A task over its pool's limit is not refused: it is accepted as `queued` with a queue
position, `QueuePosition` (1 = next to start), and starts in creation order as slots free. Its price
is fixed and its amount authorized when it is created; while it waits it holds no slot. `OnUpdate`
sees every state the SDK polls:

```go
task, err := client.Tasks.Run(ctx, params, vber.WaitOptions{
	MaxWait: 30 * time.Minute,
	OnUpdate: func(t *vber.Task) {
		if t.Status == vber.TaskQueued && t.QueuePosition != nil {
			log.Printf("queued, position %d", *t.QueuePosition)
		} else {
			log.Print(t.Status)
		}
	},
})
```

Only a task that is still `queued` can be canceled: it is free and the authorized amount is released
in full. Once the task has started (`processing`), canceling returns an error matching
`ErrTaskNotCancellable` (409 `task_not_cancellable`) and the task is not affected; it is charged
only for what it produces. A running task can return to `queued` (its place kept) and is then
cancelable again, free. A canceled task carries its `cost`: free when it was canceled while queued,
possibly charged when support stopped it after it started:

```go
if created.Status.Cancellable() {
	_, err := client.Tasks.Cancel(ctx, created.ID) // status "canceled", cost "0.0000"
	if err != nil && !errors.Is(err, vber.ErrTaskNotCancellable) {
		return err
	} // ErrTaskNotCancellable: it started in the meantime
}
```

- `QueuePosition` is a place in your own queue, not a time estimate; `QueuedAt` and `StartedAt` tell
  when the task began waiting and when it started.
- A full queue refuses the create with `ErrQueueFull` (429 `queue_full`): nothing is created or
  charged, and `Details` (`Category`, `Model`, `Queued`, `QueueLimit`) names the pool. A task that
  waits longer than the maximum queue time fails with `queue_timeout` and is not charged.
- `MaxWait` bounds only your wait: after it, `*WaitTimeoutError` carries the last state and the task
  carries on, queued or running.
- Synchronous requests never queue: over the limit they are refused with `ErrRateLimit`
  (`concurrency_limit_exceeded`). Their responses report the pool in `Meta().Concurrency`: `Limit` is
  the pool's limit, `Remaining` how many more requests you can start now — the pool's free slots, or
  fewer when your API key's own concurrency limit leaves fewer. A refusal by the key's own limit names
  no pool (`Details` has the key's `Limit` and `InUse`, no `Category`) and sends no `X-Concurrency-*`
  headers. Synchronous requests share the pool with your tasks, so heavy synchronous traffic delays
  the queued tasks of the same pool.
- `Account.Get` lists each pool's limit with what is in use and queued. A model listed in
  `Concurrency.Models` has a pool of its own; every other model counts in its category's pool.

## Lists and pagination

```go
page, err := client.Tasks.List(ctx, vber.TaskListParams{Status: vber.TaskSucceeded, Limit: 50})

for task, err := range client.Tasks.ListAll(ctx, vber.TaskListParams{Limit: 100}) {
	if err != nil {
		return err
	}
	fmt.Println(task.ID, task.Status)
}
```

## Images, embeddings, audio

```go
images, err := client.Images.Generate(ctx, vber.ImageGenerateParams{Model: "seedream-5-5", Prompt: "A red fox in fresh snow", Size: "1024x1024"})
fmt.Println(images.Data[0].URL)

f, _ := os.Open("fox.png")
edited, err := client.Images.Edit(ctx, vber.ImageEditParams{
	Model: model, Prompt: "Snowy pine forest background",
	ImageFiles: []vber.FileData{{Filename: "fox.png", ContentType: "image/png", Reader: f}}, // or Image: URLs
})

vectors, err := client.Embeddings.New(ctx, vber.EmbeddingParams{Model: model, Input: []string{"red fox", "arctic fox"}})
v, err := vectors.Vector(0)

speech, err := client.Audio.Speech.New(ctx, vber.SpeechParams{Model: model, Input: "Red foxes hunt by sound.", Voice: voice})
fmt.Println(speech.Meta().Cost) // charge from X-Cost
_, err = speech.WriteTo(out)

text, err := client.Audio.Transcriptions.New(ctx, vber.TranscriptionParams{Model: model, File: vber.FileData{Filename: "clip.mp3", Reader: clip}})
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

```go
data, _ := os.ReadFile("first-frame.png")
file, err := client.Files.Upload(ctx, "first-frame.png", "image/png", data)
task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{Model: "seedance-2-5", Input: map[string]any{"prompt": prompt, "image_url": *file.URL}}, vber.WaitOptions{})
```

A URL parameter also takes the address of a file you host. It is read when the request runs, so it must
stay publicly reachable, without a sign-in, until the request has finished; a task can wait in the
queue first. A file that cannot be read, or that the model does not take, fails with
`ErrInputUnprocessable` and the reason in its message; a task that was already created fails with the code
`input_unprocessable`. An uploaded file avoids both: it stays readable until it expires, and its type and
size are checked before you use it. The types and size a parameter takes are in its `x-file` in the
model's `input_schema`. The Files guide in the
[documentation](https://www.vber.ai/docs) has the size limits.

## Asset library

Files uploaded with `Purpose: vber.FilePurposeLibrary` (`Files.UploadWith`) stay in the account's asset
library until you delete them (one-off inputs expire after a day). The library is deduplicated by
SHA-256: uploading bytes it already holds returns the existing file and sends nothing. A library file
is usable as an input by its id (`file_…`) wherever a URL is accepted. `Files.List` / `Files.ListAll`
filter by folder, type, tag and name; `Files.Update` renames, moves and re-tags; `Files.Delete` frees
the space; `Files.DownloadContent` fetches the bytes; `Files.Usage` reports the quota (`BytesUsed` of
`BytesLimit`) with the folders. In `FileListParams` and `FileUpdateParams`, `Folder: vber.Ptr("")` is
the top level and a nil `Folder` means "every folder" / "unchanged".

**The library is opened once.** Nothing can be added to the asset library before the account has
opened it: in the console under Library, or with `client.Files.Enable(ctx)`. Opening is free and done once per
account, and the platform may require the account to have paid a total amount first (`MinPaid`;
`"0.0000"` means there is no condition). `Files.Usage` says where the account stands: `Enabled`, and
while the library is not open `MinPaid`, `Paid` and `Eligible` (whether opening it would succeed now).
Before that amount is reached, opening fails with an error matching `vber.ErrBadRequest` (`invalid_parameter`) whose message
names both amounts, and a library upload fails with `invalid_parameter` on `purpose`. `Files.Upload` and `Files.UploadWith`
never open the library for you.

```go
library, err := client.Files.Usage(ctx)
if err != nil {
	return err
}
if !library.Enabled {
	if !library.Eligible {
		return fmt.Errorf("the library opens at %s paid in total; %s so far", library.MinPaid, library.Paid)
	}
	if _, err := client.Files.Enable(ctx); err != nil { // once per account, free
		return err
	}
}
```

```go
data, _ := os.ReadFile("fox.png")
file, err := client.Files.UploadWith(ctx, vber.FileUploadParams{
	Filename: "fox.png", ContentType: "image/png", Data: data,
	Purpose: vber.FilePurposeLibrary, Folder: "characters/fox", Tags: []string{"reference"},
})
task, err := client.Tasks.Run(ctx, vber.TaskCreateParams{Model: "seedance-2-5", Input: map[string]any{"prompt": prompt, "image_url": file.ID}}, vber.WaitOptions{})

for f, err := range client.Files.ListAll(ctx, vber.FileListParams{Folder: vber.Ptr("characters/fox")}) {
	if err != nil {
		return err
	}
	fmt.Println(f.ID, f.Filename, f.Tags)
}

usage, err := client.Files.Usage(ctx)
fmt.Println(usage.BytesUsed, "of", usage.BytesLimit)
```

## Account and models

```go
acct, err := client.Account.Get(ctx)
fmt.Println(acct.Available)              // what can be authorized right now
fmt.Println(acct.Concurrency.Categories) // per category: Limit (nil: unlimited), InUse, Queued, NextTier
fmt.Println(acct.Concurrency.Models)     // models with a pool of their own

models, err := client.Models.List(ctx, vber.ModelListParams{Modality: "video"})
detail, err := client.Models.Get(ctx, "seedance-2-5", "") // InputSchema, OutputSchema, Pricing
```

A model being retired has `Status` `"deprecated"` and keeps working. `RetiresAt` (Unix seconds; `0` when no
end time is set) is when it stops: from then on it leaves the list and calls to it fail with
`model_retired` for 90 days, then with `model_not_found`. `Replacement` is the ID of the model to move to, when one is named.

A model with `Status` `"preview"` is one your account may call before it is on sale: it is never in the list, only
its detail has that status, and its parameters and prices may still change. To an account that may
not call it the name does not exist (`model_not_found`).

## Compatibility surfaces

OpenAI Videos, Anthropic Messages and OpenAI Responses are available too, for code that already speaks them:

```go
video, err := client.Videos.New(ctx, vber.VideoCreateParams{Model: "seedance-2-5", Prompt: prompt, Seconds: "5", Size: "1280x720"}, vber.WithWait(30*time.Second))
mp4, err := client.Videos.DownloadContent(ctx, video.ID, "") // or "thumbnail"

msg, err := client.Messages.New(ctx, vber.MessageParams{Model: model, MaxTokens: 1024, Messages: messages})
events, err := client.Messages.NewStreaming(ctx, params) // Stream[StreamEvent]: Type + Raw JSON

resp, err := client.Responses.New(ctx, vber.ResponseParams{Model: model, Input: "Write a tagline."})
fmt.Println(resp.OutputText())
```

## Errors

API errors are `*vber.APIError` (`Status`, `Type`, `Code`, `Message`, `Param`, `RequestID`,
`RetryAfter`, `Details`). Match the class with `errors.Is`:

| Sentinel | HTTP | Codes |
|---|---|---|
| `ErrBadRequest` | 400 | `invalid_parameter`, `missing_parameter`, `unsupported_parameter`, `invalid_json` |
| `ErrAuthentication` | 401 | `invalid_api_key`, `revoked_api_key` |
| `ErrBilling` | 402 | `insufficient_balance`, `spend_limit_exceeded`, `account_restricted` |
| `ErrMaxCostEstimateExceeded` | 402 | `max_cost_estimate_exceeded` |
| `ErrPermissionDenied` | 403 | `account_suspended`, `ip_not_allowed`, `scope_not_allowed` |
| `ErrNotFound` | 404 | `model_not_found`, `resource_not_found` |
| `ErrModelRetired` | 404 | `model_retired` |
| `ErrConflict` | 409 | `request_in_progress` |
| `ErrTaskNotCancellable` | 409 | `task_not_cancellable` |
| `ErrIdempotencyKeyReused` | 422 | `idempotency_key_reused` |
| `ErrContentRejected` | 422 | `content_rejected` |
| `ErrInputUnprocessable` | 422 | `input_unprocessable` |
| `ErrRateLimit` | 429 | `concurrency_limit_exceeded`, `rate_limit_exceeded`, `rejection_rate_exceeded` |
| `ErrQueueFull` | 429 | `queue_full` |
| `ErrInternal` | 500 | `internal_error` |
| `ErrGenerationFailed` | 502 | `generation_failed` |
| `ErrServiceUnavailable` | 503 | `service_unavailable` |
| `ErrGatewayTimeout` | 504 | `timeout` |

Some classes also match a broader one:

- `ErrMaxCostEstimateExceeded` matches `ErrBilling`.
- `ErrTaskNotCancellable` matches `ErrConflict`, and `ErrQueueFull` matches `ErrRateLimit`.
- The three 422 classes (`ErrIdempotencyKeyReused`, `ErrContentRejected`, `ErrInputUnprocessable`)
  match `ErrUnprocessable`.
- The four 5xx classes match `ErrServer`.

Transport failures are a `*ConnectionError` and match `ErrConnection` (and `ErrTimeout` for timeouts).
`queue_timeout` is never returned by a call: it is the `Code()` of the `*TaskFailedError` of a task
that waited longer than the maximum queue time (not charged).

```go
var apiErr *vber.APIError
switch {
case errors.Is(err, vber.ErrQueueFull) && errors.As(err, &apiErr):
	log.Printf("%d tasks already queued; retry in %s or cancel some", apiErr.Details.Queued, apiErr.RetryAfter)
case errors.Is(err, vber.ErrBilling):
	// top up
case errors.As(err, &apiErr):
	log.Printf("%s: %s (request %s)", apiErr.Code, apiErr.Message, apiErr.RequestID) // quote the request id to support
}
```

A model that was on sale and was retired within the last 90 days answers `model_retired` instead of
`model_not_found`. `ErrModelRetired` also matches `ErrNotFound`, so a handler for a missing model still catches it; it is
never retried and nothing is charged. `Details.RetiredAt` is when the model was retired (Unix seconds) and `Details.Replacement`
the ID of the model to use instead: `""` when none is named or it is no longer on sale. After 90 days the ID
answers `model_not_found` like any unknown name. A replacement can take different input and has its own
price: read its model detail before switching.

```go
var apiErr *vber.APIError
if errors.Is(err, vber.ErrModelRetired) && errors.As(err, &apiErr) && apiErr.Details != nil {
	// RetiredAt is Unix seconds; Replacement is "" when no model is named
	retired := time.Unix(apiErr.Details.RetiredAt, 0).UTC().Format(time.DateOnly)
	log.Printf("retired on %s; switch to %q", retired, apiErr.Details.Replacement)
}
```

`Message` may be a sanitised explanation from the model backend: treat it as untrusted text.

## Retries, timeouts and idempotency

- Connection errors and timeouts (while the response body is read too),
  `429` and `503` are retried with exponential backoff (0.5 s, 1 s, 2 s … with jitter), waiting
  exactly `Retry-After` when sent. A `Retry-After`
  longer than `WithMaxRetryDelay` is returned at once. Never retried: `409 task_not_cancellable`, and
  a `429 concurrency_limit_exceeded` whose `Details.Limit` is `0` (the model is not available to your
  account, or your API key's own concurrency limit is 0).
- Every POST carries an `Idempotency-Key` (`sdk-<uuid>`), the same on every retry: the API replays the
  first result instead of running and charging twice. `WithIdempotencyKey` makes a request safe to
  repeat across processes (keys are kept for 24 hours).
- A `409 request_in_progress` means an earlier attempt of the same call is still running. It does
  not count as a retry: the call is repeated under the same key for up to 10 minutes
  (`WithMaxRetries` 0 turns this off), so you get the first result instead of an error. Every error
  of a POST carries the key it was sent under in `IdempotencyKey`: to try again, repeat the same
  call with that key. A new key could run and charge it twice.
  That holds after a `200` as well: a stream that fails or breaks off, and an answer that cannot be
  read, carry the key too.
  The context's own error carries no
  key: set `WithIdempotencyKey` when you may repeat a call you cancel.
- `WithWait` and `Tasks.Run` raise the timeout of that attempt to the wait plus 15 s when it is
  shorter, that of your own `http.Client` included. A `ResponseHeaderTimeout` of your own transport
  cannot be raised: the wait stays 15 s under it instead, so keep it at 75 s or more for the full
  60 s. A `RoundTripper` of your own that is not an `*http.Transport` (a wrapper, instrumentation)
  may time out in ways the SDK cannot see: through it the wait is at most 20 s.
- The context bounds everything; canceling it stops retries, waits and polling at once.
- A canceled or expired context returns the context's own error (`context.Canceled` or
  `context.DeadlineExceeded`, as `ctx.Err()` gives it), which matches neither `ErrConnection` nor
  `ErrTimeout`. The SDK's own timeout matches `ErrTimeout` and `context.DeadlineExceeded`, never
  `context.Canceled`. While a task is waited for, the context's error comes wrapped in a
  `*WaitCanceledError` that carries the `TaskID`. While a stream is being read, it ends the stream with a `*ConnectionError` that wraps
  it: `errors.Is(stream.Err(), context.Canceled)` holds.

## Webhooks

Verify every delivery over the **raw** body before trusting it:

```go
http.HandleFunc("/hooks/vber", func(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	event, err := client.Webhooks.VerifyRequest(body, r.Header, vber.VerifyOptions{})
	if err != nil { // errors.Is(err, vber.ErrWebhookVerification)
		http.Error(w, "bad signature", http.StatusBadRequest)
		return
	}
	if event.Type == "task.succeeded" {
		task, _ := event.Task() // the full task snapshot
		deliver(task)
	}
	w.WriteHeader(http.StatusNoContent)
})
```

- `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`; during a secret
  rotation the header carries one `v1` per active secret, and several secrets may be configured.
- Signatures older than `Tolerance` (default 5 minutes) are refused, against replays.
- Delivery is at least once and unordered: de-duplicate on `event.ID` (the `X-Event-Id` header).
- `vber.SignWebhook(body, secret, time.Now())` produces a header for testing your own handler.

## Money

Money is a USD decimal string, never a float. Amounts (`cost`, `cost_estimate`, `balance`,
`available`, `min_charge`, limits) have exactly four places (`"1.3955"`); catalogue unit prices
(`PriceItem.Price`) have 4 to 9 (`"0.2790924"`) and are never rounded: a charge sums quantity × unit
price and rounds up once to $0.0001. The helpers parse both exactly:

```go
var total int64
for _, t := range page.Data {
	if t.Cost != nil {
		n, _ := vber.ToNanoUSD(*t.Cost)
		total += n
	}
}
fmt.Println(vber.FormatUSD(total)) // "12.4310"

perSecond, _ := vber.ToNanoUSD("0.2790924")
fmt.Println(vber.FormatUSD(30 * perSecond)) // "8.3728": 30 s, rounded up once
```

A price line with `Increment` is charged by the started unit: the quantity is rounded up to a multiple of it before the
price applies (`"1"` on `output_second`: every started second). A line with an `output.` condition is charged
per returned file, each rounded by itself. `Quote` does this arithmetic for you.

## Response metadata and raw JSON

Every response has `Meta()` (`RequestID`, `Cost` from `X-Cost`, `RateLimit`, `Concurrency` — from
`X-Concurrency-*` on a synchronous generation response: the `Limit` of the pool it counted in and
`Remaining`, how many more requests you can start now (the pool's free slots, or fewer when your API
key's own concurrency limit leaves fewer); nil when the pool is unlimited — `IdempotencyKey`,
`Header`) and `RawJSON()`, the body exactly as received — fields added to the API after this SDK
version included.
