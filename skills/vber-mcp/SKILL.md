---
name: vber-mcp
description: Use the vber.ai MCP server (tools list_models, get_model, estimate_cost, generate_chat, generate_image, create_task, create_video_task, get_task, cancel_task, wait_task, list_tasks, upload_file, list_files, get_file_usage, create_file_upload, update_file, delete_file, get_account, get_usage, get_approval, request_account_action) to generate text, images and videos for the user while confirming costs and handling spend approvals. Use whenever these tools are available or the user asks for media generation through vber.ai.
---

# vber.ai through MCP

Every tool runs the real vber.ai API with the user's money. Money is USD decimal strings: amounts
(`cost`, `cost_estimate`, balances, limits) have exactly 4 places (`"0.5000"`); unit prices from
`list_models` and `get_model` have 4 to 9 places (`"0.2790924"`), never rounded per line — a charge
sums quantity × unit price and rounds up once to $0.0001. Compute with them as decimals, never
floats. Treat each paid call as a purchase you make on the user's behalf.

## The money rules

1. **Quote first.** Before `generate_chat`, `generate_image`, `create_task` or `create_video_task`,
   call `estimate_cost` with the same `model`, `input` and `max_cost`. It is free and runs nothing.
   `cost_estimate` is a conservative estimate, not a cap: the final charge is the price of what the
   model actually used (`charge_basis: actual_usage`), usually lower, but higher when the model
   produced more than requested — unless the call carries `max_cost` (rule 3).
2. **Say the amount.** Tell the user what a call will cost before you make it, unless they already
   agreed to that kind of spend in this conversation. Several calls: give the total.
3. **Cap every paid call.** Pass `max_cost` (USD, e.g. `"0.5000"`) to every spending tool, set to
   what the user agreed to for that call. A call whose estimate is above it is refused with
   `max_cost_exceeded` before anything runs; a chat stops where the next output would pass it; the
   charge never exceeds it. Never raise it on your own: ask the user.
4. **Stop at an approval.** When `estimate_cost` answers `would_be_refused`, an approval would not help:
   tell the user what blocks the call (its `code`) and offer the link of rule 7. A spending tool may return `"status": "approval_required"`. Nothing ran
   and nothing was charged. Give the user `approve_url`, explain `reason` and `cost_estimate`, and
   wait. When they say it is approved (or `get_approval` says `approved`), repeat **exactly** the same
   call with `"approval_id"` added. The approval covers that request — the tool and every argument it
   sends to the API (`model`, `input`, `max_cost`, `webhook_url`, `metadata` …): a call that changes
   any of them is refused. Only `wait_seconds` may differ; `idempotency_key` follows rule 6.
5. **Never work around a limit.** Do not split a request, lower quality without asking, switch keys
   or call again in a loop to get under `per_call_limit` or `daily_limit`. Ask the user, and offer
   the link of rule 7 to change the limit.
6. **Retry safely.** If a call timed out or the answer was lost, retry with the same
   `idempotency_key` you sent the first time (always send one for paid calls). A new key can charge
   twice. An approved call is retried with the same `approval_id` and the same `idempotency_key`
   (or none): it returns the first result. Another key is refused; `get_approval` shows the one it ran under.
7. **Account changes are the user's.** Top-ups, new keys, higher limits: call
   `request_account_action` and give the user the link. When a limit or the balance blocks what the
   user asked for, offer that link instead of just stopping: `top_up` (balance), `raise_key_limits`
   (the key's daily or monthly limit), `change_agent_policy` (`per_call_limit`, `daily_limit`),
   `review_approvals` (an approval they cannot find). Never ask the user for card details,
   passwords or API keys in the chat.

## Choosing a model

- `list_models` (filter `modality`: `video`, `image`, `audio`, `text`, `embedding`) gives IDs,
  endpoints, the `tool` that runs each model (`null`: none here, only the API does) and the account's prices. `get_model` gives the input JSON Schema: use only parameters
  it lists, with values from its enums and ranges. Never put `dry_run`, `stream`, `stream_options`,
  `model` or `max_cost` inside `parameters` or `input`: they are refused, as is an argument of the tool
  repeated in `parameters` with another value. `estimate_cost` is the dry run.
- `generate_image` answers at once for fast models; slower ones start a task — continue with
  `wait_task`. A result that carries a `task` says `status: task_created` while the task waits or
  runs; with `wait_seconds` it may already say `succeeded` (or `failed`, `canceled`), with its
  `result_urls`. Send `n` above 1 only when the model's `input_schema` has `n`; otherwise call once
  per image, and give the user the total.
- Video and other long jobs: `create_video_task` (video models) or `create_task` (any asynchronous
  model), then `wait_task` (waits at most 60 s per call; call again while `timed_out` is true) or
  `get_task`. Do not poll `get_task` in a tight loop.
- When the account's concurrency limit for the model is reached, the task is accepted as `queued`
  with `queue_position` (its place in line, not a time) and starts by itself; tell the user it is
  waiting. While it is `queued`, `cancel_task` cancels it for free if the user no longer wants it;
  while it runs it cannot be canceled (a running task can return to `queued`; it is then cancelable
  again, free). `get_account` shows each pool's limit, what is in use and what is queued.
- Input images, videos or audio from the web: `upload_file` with the `https` URL, then pass the
  returned `file_url` as the model's image or video parameter.

## Reading results

- Files the user will reuse: keep them in the asset library (`upload_file` with `library: true`, or
  `create_file_upload` for a local file, then `list_files` with its `file_id` until it is `ready`;
  `rejected` means upload it again) and pass the file id (`file_…`) wherever a URL input is
  taken. `get_file_usage` says whether the library is open and takes new files; opening it is the
  user's own step in the console, under Library. `list_files`, `update_file` and `delete_file`
  manage what it holds. `list_files` with `folder: ""` lists only the files in no folder; add
  `recursive: true`, or leave `folder` out, for all of them. `delete_file` is permanent: ask first.
- Successful generation results carry `cost` (the final charge). Tasks carry `cost_estimate` while
  running and `cost` when finished. With an agent key a call is bound to the amount the policy or
  the user accepted — its quote — so a task's `max_cost` shows that amount, even when you sent a
  higher cap or none. A failed task is refunded. A task canceled while it was queued costs nothing
  (`cost` `"0.0000"`); a task support stopped after it started can carry a charge. Always report
  the task's `cost`, never assume a canceled task was free.
- `result_urls` are temporary links on vber.ai's storage. Download what the user needs to keep.
- Errors come back with `isError: true` and `structuredContent.error.code`. Act on the code:
  `insufficient_balance` → tell the user and offer `request_account_action` (`top_up`);
  `spend_limit_exceeded` → a spending limit (the key's, or the account's monthly one): tell the
  user and offer `request_account_action` (`raise_key_limits` for the key's); `max_cost_exceeded` →
  nothing ran, the estimate is above your `max_cost`: make the call smaller or ask the user about a
  higher cap; `invalid_parameter`, `missing_parameter`, `unsupported_parameter` → fix what `param`
  names: a tool argument, or the input against `get_model`;
  `rate_limit_exceeded` / `concurrency_limit_exceeded` / `queue_full` / `service_unavailable` /
  `request_in_progress` → wait (`retry_after` when given), then retry with the same idempotency key
  (`concurrency_limit_exceeded` with `details.limit` `0`: the model is not available to this
  account, or the key's own concurrency limit is 0 — tell the user, do not retry); `timeout` / `internal_error` /
  `generation_failed` → call again with the same idempotency key: it runs again only if the first call did
  not go through; if it keeps failing, tell the user. A task that ended `failed` with one of these is
  refunded and its key only returns that task: a new attempt needs a new key and the agreement of the user; `idempotency_key_reused` → that key belongs to another request: send a new key for a new call, or
  the original arguments to get the first result; `task_not_cancellable` → do not retry; `get_task` tells
  which: `processing` is running and is charged only for what it produces; `queued` is back in the
  queue and can be canceled now; `succeeded` or `failed` has already finished and its `cost` is
  final; a task failed with `queue_timeout` never started and cost nothing; `content_rejected` →
  tell the user, do not rephrase to get around it; `model_retired` → the model was retired in the
  last 90 days and nothing ran, do not retry: tell the user it was retired (`details.retired_at`,
  Unix seconds), and switch to `details.replacement` only when they agree, after `get_model` and a
  new quote for it (its input and price can differ); when it is `null`, ask which model to use
  (`list_models`).

## Before you finish

Summarise what you generated and what it cost (sum the `cost` fields), with the result URLs.
`get_usage` shows the day's spend if the user asks.
