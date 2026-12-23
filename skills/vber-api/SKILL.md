---
name: vber-api
description: Write or run code that calls the vber.ai REST API (https://api.vber.ai/v1, OpenAI-compatible chat, images, audio, unified tasks for video) correctly and safely — authentication, money format, dry_run quotes, max_cost caps, idempotency, task polling and webhooks, error handling. Use when writing integrations, scripts or SDK code against vber.ai.
---

# vber.ai REST API

Reference: `/llms-full.txt` on the vber.ai site (the whole API in plain text) and `/openapi.json`.

## Essentials

- **Base URL** `https://api.vber.ai/v1`; **auth** `Authorization: Bearer sk-vb-…` from an
  environment variable (`VBER_API_KEY`), never hard-coded or logged. Sandbox keys
  (`sk-vb-test-…`) are never charged: they validate and quote like a live key, then return a fixed
  sample instead of calling the model — use them for tests (what differs:
  https://www.vber.ai/docs/sandbox).
- **Money** is a decimal string in USD. Parse every one as a decimal, never a float. Amounts
  (`cost`, `cost_estimate`, `balance`, `available`, `min_charge`, spending limits) have exactly 4
  places (`"1.3955"`); catalogue unit prices (`pricing.items[].price`, `pricing.starting_price.price`) have
  4 to 9 places (`"0.2790924"`) and are never rounded per line — a charge sums quantity × unit price
  and is rounded up once to $0.0001. Do not validate or quantize prices to 4 places.
  The charge of a call is `usage.cost` (chat, embeddings), top-level `cost` (images, audio), or
  `cost` on a finished task; every billed response also has the `X-Cost` header.
- **Spend so far**: `GET /v1/account` → `key.day_spend` and `key.month_spend` (this key, UTC day
  and month; against `key.daily_limit` / `key.monthly_limit`), `limits.month_spend` (the account,
  against `limits.monthly_spend_limit`), `balance` and `available`. `/v1` has no usage endpoint: sum
  the `cost` of your own calls for a run's total.
- **Models**: `GET /v1/models` (filter `modality`, `task_type`) and `GET /v1/models/{id}` (input
  JSON Schema, prices). Send only parameters the schema lists: in a task's `input` and in MCP tool calls any other member is refused with `unsupported_parameter` (`param` names it).
  A model with `status: "deprecated"` still works; `retires_at` (Unix seconds, when set) is when it stops and calls fail with `model_retired` (for 90 days, then `model_not_found`), and `replacement` (when set) is the model ID to move to.
- **Async models** (video and long jobs) use `POST /v1/tasks` with `{"model", "input"}`; the model's
  `endpoint` field says which path to call.

## Spend safely

1. Quote before paying: add `"dry_run": true` to the same request body. The answer is
   `{"object": "quote", "cost_estimate", "charge_basis": "actual_usage", "max_cost"}`; nothing runs,
   nothing is charged. `cost_estimate` is a conservative estimate, not a cap: the final charge is the
   price of what the model actually used (tokens, images, output seconds …), usually lower, and can be
   higher (a model that used more than estimated) unless the call carries `max_cost` (step 3).
2. Show or check the amount before the real call (a budget check in code, or the user's confirmation).
3. **Cap every paid call with `max_cost`** (USD, at most 4 decimals, e.g. `"max_cost": "0.5000"`; the
   header `X-Max-Cost` does the same for OpenAI- or Anthropic-compatible clients, and both must agree
   when both are sent). A request whose estimate is above it is refused with `402 max_cost_exceeded`
   before anything runs; a stream ends with finish reason `length` where the next output would pass
   it; the charge never exceeds it. Set it to what you or the user agreed to spend on that call.
4. Send `Idempotency-Key: <uuid>` on every paid request and reuse it on retries: the same key and body
   returns the first result instead of charging again (24 hours). A different body with a used key is
   `422 idempotency_key_reused`; a first request still running is `409 request_in_progress`.
5. Retry only `429`, `503`, `409 request_in_progress` and network failures (connection error, timeout,
   lost answer), always with the same `Idempotency-Key`, honoring `Retry-After` and backing off.
   On `request_in_progress` keep retrying for up to 10 minutes: a new key could run and charge twice.
   Never retry `409 task_not_cancellable`, nor a `429 concurrency_limit_exceeded` whose
   `details.limit` is `0` (the model is not available to the account, or the API key's own
   concurrency limit is 0).
   `500`, `502` and `504` may succeed on a retry: when nothing was charged (no `X-Cost`, or
   `0.0000`), retry once or twice with the **same** key — the request runs again, and one that did go
   through is not run twice — then report it. The one charged failure is a stream that broke after
   delivering output: its `502` (with `X-Cost`, or the stream's `usage.cost`) is final for its key, and
   running again is a new paid request with a new key, so ask first.
   Never retry `402` until the user tops up or raises the limit, nor `422 content_rejected`.
6. A task that exists keeps running and is charged even when your code loses sight of it. Store its
   `id` as soon as it is created; when a status poll fails (`5xx`, timeout, lost connection), poll that
   `id` again. Never create the task a second time because a poll failed.

## Tasks

- `POST /v1/tasks` returns the task; `Prefer: wait=N` (N ≤ 60) blocks until it finishes or N passes.
- **Concurrency and the queue.** Each model category (`text`, `image`, `video`, `audio`,
  `embedding`) has a concurrency limit per account, and some models have one of their own
  (`GET /v1/account` → `concurrency.categories` / `concurrency.models`, with `in_use` and `queued`).
  A task over its pool's limit is not refused: it is accepted as `queued` with `queue_position`
  (1 = next; a place, not a time) and starts in order; its price is fixed and its amount authorized
  at creation. A full queue is `429 queue_full` (nothing created or charged; wait `Retry-After` or
  cancel queued tasks); a task that waits longer than the maximum queue time fails with
  `queue_timeout`, not charged. Synchronous requests never queue: over the limit they are
  `429 concurrency_limit_exceeded`; their responses carry `X-Concurrency-Limit` (the pool's limit)
  and `X-Concurrency-Remaining` (how many more requests can start now: the pool's free slots, or
  fewer when the API key's own concurrency limit leaves fewer). A `429` from the key's own limit
  names no pool in `details` and carries neither header. There is no token-throughput limit.
- **Cancel** (`POST /v1/tasks/{id}/cancel`) works only while the task is `queued`: free, the
  authorized amount released, the answer is the `canceled` task (a task already canceled is
  returned as it is, with its `cost`). Once it has started (`processing`) or finished, the answer
  is `409 task_not_cancellable` — do not retry: a running task is charged only for what it
  produces, a finished one keeps its final `cost`. The 409 describes that moment: a running task
  can return to `queued` (place kept) and is then cancelable again, free.
- Prefer webhooks (`webhook_url` per task or an account endpoint) over polling; verify
  `X-Vber-Signature: t=<ts>,v1=<hex>` = HMAC-SHA256(secret, `ts + "." + raw body`) and de-duplicate
  on `X-Event-Id`. If you must poll `GET /v1/tasks/{id}`, back off (5 s, then longer).
- Terminal states: `succeeded` (`output` has the result URLs, `cost` the charge), `failed` (`error`
  with the same vocabulary as API errors), `canceled` (free when canceled while queued; a task
  support stopped after it started can carry a charge, shown in `cost`). Result URLs expire with the
  retention period: copy what you keep.

## Asset library

Reference files used again and again go in the asset library: `POST /v1/files` with
`purpose: "library"` (plus `sha256`, required; optional `folder`, `tags`) keeps the file until it is
deleted, where a plain upload expires after a day. The library is deduplicated by SHA-256: when it
already holds the bytes, the answer is that file without `upload`, and there is nothing to PUT. Use
a file as an input by its id (`file_…`) wherever a URL is accepted. `GET /v1/files` lists
(`folder`, `recursive`, `type`, `tag`, `q`, `cursor`), `PATCH /v1/files/{id}` renames, moves and
re-tags, `GET /v1/files/{id}/content` redirects to the bytes, `DELETE /v1/files/{id}` deletes for
good (ask the user first), and `GET /v1/files/usage` is the quota (`bytes_used` of `bytes_limit`); a
full library answers `400 invalid_parameter` on `size`.

The account opens its library once before anything can be added: in the console under Library, or
with `POST /v1/files/enable` (no body, free; answers the same object as `GET /v1/files/usage`, and
changes nothing when the library is open). The platform may require the account to have paid a
total amount first. `GET /v1/files/usage` says where it stands: `enabled`, `enabled_at`, `min_paid`
(`"0.0000"` = no condition), `paid`, and `eligible` (opening would succeed now). Until `paid`
reaches `min_paid`, `POST /v1/files/enable` answers `400 invalid_parameter` with both amounts in
the message; creating a library file in a library that is not open answers `400 invalid_parameter`
on `purpose`. Opening is the account owner's decision: when the library is not open, tell the user
(and what it takes, from `usage`) and open it only when they ask; an upload never opens it.

```sh
curl https://api.vber.ai/v1/files -H "Authorization: Bearer $VBER_API_KEY" -H "Content-Type: application/json" \
  -d '{"filename":"fox.png","content_type":"image/png","size":482113,"sha256":"<hex sha-256>","purpose":"library","folder":"characters/fox"}'
```

## Errors

`{"error": {"type", "code", "message", "param", "request_id"}}` — branch on `code` (then `type`), log
`request_id`, show `message` to people. These are all the codes there are (the `x-error-catalog` of
`/openapi.json`); a failed task's `error` uses the same vocabulary:

| Status | `type` | `code` | What to do |
|---:|---|---|---|
| 400 | `invalid_request_error` | `invalid_parameter`, `missing_parameter`, `unsupported_parameter`, `invalid_json` | Fix the request against the model's input schema (`param` names the field); do not resend it unchanged. |
| 401 | `authentication_error` | `invalid_api_key`, `revoked_api_key` | Stop: the key is wrong or revoked. Ask the user for a valid key. |
| 402 | `billing_error` | `insufficient_balance`, `spend_limit_exceeded`, `max_cost_exceeded`, `account_restricted` | Money: stop and tell the user (top up, raise the key's limit, settle the account). `max_cost_exceeded`: nothing ran; the request's estimate is above its `max_cost` — make it smaller or ask before raising the cap. |
| 403 | `permission_error` | `account_suspended`, `ip_not_allowed`, `scope_not_allowed` | Stop and tell the user; the account or key settings must change. |
| 404 | `not_found_error` | `model_not_found`, `model_retired`, `resource_not_found` | Check the id (`GET /v1/models` lists the current names). `model_retired`: the model was retired in the last 90 days (`details.retired_at`, Unix seconds); do not retry. Tell the user, then switch to `details.replacement` if they agree — read its input schema and price with `GET /v1/models/{id}` first, both can differ. When it is `null`, ask which model to use. |
| 409 | `conflict_error` | `request_in_progress` | The first request with this key is still running: wait, then retry with the same key. |
| 409 | `conflict_error` | `task_not_cancellable` | The task has started or finished: it can no longer be canceled and is not affected. Do not retry: a running task is charged only for what it produces (cancelable again if it returns to `queued`); a finished one keeps its final `cost`. |
| 422 | `invalid_request_error` | `idempotency_key_reused` | The key belongs to a different body: a new request needs a new key. |
| 422 | `content_error` | `content_rejected` | Tell the user; never rephrase to get around it. |
| 422 | `invalid_request_error` | `input_unprocessable` | The input media cannot be used: supply another file. |
| 429 | `rate_limit_error` | `concurrency_limit_exceeded`, `rate_limit_exceeded`, `rejection_rate_exceeded` | Wait for `Retry-After`, then retry with the same key; for `rejection_rate_exceeded`, first stop sending what was rejected. `concurrency_limit_exceeded` with `details.limit` `0`: the model is not available to the account, or the API key's own concurrency limit is 0 — stop. |
| 429 | `rate_limit_error` | `queue_full`, `queue_timeout` | `queue_full`: the pool's task queue is full, nothing was created or charged — wait for `Retry-After` (or cancel queued tasks), then retry with the same key. `queue_timeout` is only a failed task's `error.code`: it never started and was not charged. |
| 500 | `api_error` | `internal_error` | Nothing was charged. Retry once or twice with the same key, then report it with `request_id`. |
| 502 | `api_error` | `generation_failed` | The generation failed; read what it cost: `X-Cost`, a stream's `usage.cost` or the task's `cost` (`0.0000` or absent: nothing). Uncharged: retry once or twice with the same key, then report it. A charged one (a stream that failed after delivering output) replays under its key, and a failed task is final: a new attempt needs a new key. |
| 503 | `api_error` | `service_unavailable` | Wait for `Retry-After`, then retry with the same key. |
| 504 | `api_error` | `timeout` | Timed out; nothing was charged. Retry once or twice with the same key, then report it. |

## Do not

- Put a key in code, a URL, a log line or a front-end bundle.
- Use an agent key (`/v1` refuses it; it is for the MCP server).
- Loop paid calls without a budget (a `max_cost` on each call and a total you track), or treat a quote
  as a charge or a cap (`cost_estimate` is an estimate; the charge is `cost`, and only `max_cost`
  bounds it).
