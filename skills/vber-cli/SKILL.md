---
name: vber-cli
description: Drive the vber command-line client (vber models, quote, run chat|image|video|audio|upscale, tasks, account, usage) from a terminal or script with JSON output, stable exit codes and cost confirmation. Use when the vber binary is installed or the user asks to generate media from the command line.
---

# The vber CLI

Reference: `vber --help`, `vber <command> --help` and the CLI guide, https://www.vber.ai/developers/cli (Markdown: https://www.vber.ai/developers/cli.md).

## Ground rules

- **Never pass a key on the command line.** The CLI reads it from `vber auth login` (OS keychain)
  or `VBER_API_KEY`. Do not echo, log or paste keys. Agent keys do not work here (they are
  MCP-only); the CLI uses the user's regular or sandbox key. A stored key is only sent to the API
  it was logged in for: when `--base-url`, `VBER_BASE_URL` or `base_url` names another one the
  command exits `2` without sending it — tell the user; never work around it by copying the key.
- **Always add `--json`** (or set `VBER_OUTPUT=json`) and branch on the **exit code**, not on text:
  `0` ok, `1` unexpected error, `2` usage, `3` auth, `4` permission, `5` not found, `6` billing
  (balance, spend limit or an estimate above `--max-cost`), `7` rate limit (or a full task queue),
  `8` invalid request, `9` content rejected, `10` conflict (request still running under the same
  idempotency key, or a task that has started or finished and can no longer be canceled), `11` server,
  `12` network, `13` canceled, `14` still queued or running at `--timeout`, `15` webhook signature
  invalid, `130` interrupted
  (or not confirmed at a prompt). `vber exit-codes --json` lists them as
  `[{"code", "name", "meaning"}]`. With `--json` a failure also prints
  `{"error": {"type", "code", "message", "exit_code", …}}` on stderr.

## Cost confirmation

1. `vber quote <model> --input '<json>' --max-cost <usd> --json` (or the same `run` command with
   `--dry-run`) — validates exactly like the real call and returns `cost_estimate`, a conservative
   estimate, without charging. It is not a cap: the final charge follows actual usage, usually
   lower, higher only when the model produced more than requested — unless the run has `--max-cost`.
2. Tell the user the amount; run only after they agree (or the amount is within what they
   pre-approved for this session).
3. **Run with `--max-cost <usd>`** set to the amount the user agreed to (`VBER_MAX_COST` sets it
   for a whole session). A run whose estimate is above it exits `6` with `max_cost_exceeded` before
   anything runs or is charged; the charge never exceeds it. `--max-cost none` removes a cap set by
   the variable or the profile.
4. With `--json`, or without a terminal on stdin, the CLI never prompts. At a terminal it shows the
   estimate first and asks `[Y/n]` from `confirm_above` (default $0.10); a yes sends that amount as
   the run's `max_cost`. `--yes` skips the question (and sets no cap: pass `--max-cost`).
5. Give every paid run your own key: generate one (`uuidgen`) and pass `--idempotency-key <key>`.
   If the run was cut off (exit `12`, `130`, a killed process, a lost answer) or exited `7` or `10`
   (wait `error.retry_after` seconds when given), rerun the identical command with the same key: you
   get the first result, never a second charge. This holds with local files too (an upload is
   reused while the API still has it). A failure with exit `12` or `130` names the key the request
   went out with (`error.idempotency_key` with `--json`): rerun with that key when you had not
   given one. Once a task exists the error also carries `error.task_id`: follow it with
   `vber tasks wait <task_id>` instead of rerunning. A changed request needs a new key (the old
   one fails with exit `8`, `idempotency_key_reused`). Exit `11` (server) is a failure to report, not
   to rerun under the same key: it charged nothing unless `error.cost` is above `0.0000` (a chat
   stream that failed after delivering output), and then that key only returns the same error.
6. Exit code `6` is money: report it and point the user to the console's billing page; do not retry.
   For `max_cost_exceeded` make the request smaller or ask the user before raising `--max-cost`.
7. **`-o` never costs a second run.** An existing `-o` file without `--force` exits `2` before
   anything is sent. If saving fails after a paid run (exit `1` with `error.task_id` or
   `error.request_id`), the result is on stdout; get the files with `error.hint`
   (`vber tasks download <task_id> -o …`, or a rerun under `error.idempotency_key`).

## Common flows

```sh
vber models list --modality video --json
vber models get <model> --json                      # input schema → flags; retires_at / replacement on a model being retired
vber quote <model> --input @input.json --max-cost 1.00 --json
vber run video <model> "prompt" --duration 5 --max-cost 1.00 --no-wait --json   # the queued task
vber tasks wait <task_id> --timeout 10m -o ./out/ --json         # exit 14 = still queued or running
vber tasks cancel <task_id> --json      # only while queued (free); exit 10 while it runs or once finished
vber run chat <model> "question" --max-cost 0.05 --no-stream --json
vber account --json; vber usage --json
vber files upload ref.png --folder characters --tag reference --json   # asset library; then pass file_… to any media flag
```

A task over the account's concurrency limit is accepted as `queued` with `queue_position` and starts
by itself; `vber account --json` shows each pool's limit, `in_use` and `queued`. A queued task
can be canceled for free; a started or finished one cannot (exit `10`, `task_not_cancellable`: do
not retry). `error.hint` says which: a running task is charged only for what it produces (follow it
with `tasks wait`; if it returns to the queue it is `queued` again and cancels for free), a finished
one already carries its final `cost`. A `canceled` task is free when it was canceled while queued;
one support stopped after it started can carry a charge, so report its `cost`, never assume zero. A
full queue exits `7` with `queue_full` (nothing created or charged): wait `error.retry_after`
seconds and rerun with the same idempotency key.

Exit `5` with `model_retired` means the model was retired in the last 90 days (after that the ID
exits `5` with `model_not_found`); nothing was charged, do not retry. `error.details.retired_at`
(Unix seconds) says when and `error.details.replacement` names the model to use instead, or is
`null`. Tell the user; switch only when they agree, after `vber models get <replacement> --json`
and a new quote, because its inputs and price can differ. With `null`, ask which model to use
(`vber models list --json`).

Model parameters become flags (`image_url` → `--image-url`); local files given to media flags are
uploaded for you as one-off inputs (kept a day).

**Asset library** (`vber files`): files kept until deleted, for references used again and again.
`files upload <path>... [--folder] [--tag]` is deduplicated by SHA-256 (`files[].existing` is true
when the library already held the bytes; nothing is sent); pass the returned `file_…` ID to any
media flag in place of a URL or path. `files ls` (`--folder`, `--recursive`, `--type`, `--tag`,
`--query`), `files mv <id>` (`--name`, `--folder`, `--tag`), `files get <id> -o …`,
`files usage --json` (the quota: `bytes_used` of `bytes_limit`; and whether the library is open:
`enabled`, `min_paid`, `paid`, `eligible`). The account opens its library once before anything can
be added (`files enable`, or the console under Library); the platform may require a total paid
amount first (`min_paid`; `"0.0000"` = none). An upload to a library that is not open fails with
`invalid_parameter` on `purpose` (exit 8), and `files enable` fails the same way (exit 8, both
amounts in the message) until `paid` reaches `min_paid`. Opening is the account owner's decision:
report what `files usage --json` says and run `files enable` only when the user asks. `files rm <id>... --yes` deletes
for good: ask the user first, and never pass `--yes` on your own. Results print to stdout, progress and errors to stderr.
