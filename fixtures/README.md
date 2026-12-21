# SDK fixtures

HTTP exchanges replayed by the unit suites of all five SDKs. Each `<name>.json` holds the `request`
that was sent and the `response` (status, the platform headers an SDK reads, and the body as JSON,
`body_text` for event streams or `body_base64` for binary).

They were recorded from a test deployment of the platform with a test key: the volatile transport
headers are dropped and the bodies are the API's own, except that storage addresses are written as
the platform's public ones (`https://cdn.vber.ai/…` for results, `https://storage.vber.ai/uploads/…`
for pre-signed uploads, access key `EXAMPLEKEY`), so a pre-signed URL here no longer verifies. The
task queue is recorded for real: the video model was slowed down until the test account's video pool
was full, so `task_queued` is a task waiting with its `queue_position`, `task_cancel` its free cancel
and `error_409_not_cancellable` the answer to canceling a task that has started. Exchanges the test
deployment cannot produce carry `"synthetic": true` and a `note`: `speech` and `transcription` (no
audio model there), `error_429` (a synchronous request over its pool's limit, not reproducible on
demand), `error_429_queue_full` (a full queue needs 100 queued tasks) and `error_503` (a real envelope
with a shortened `Retry-After`).

`webhook.json` is a signature vector: a real `task.succeeded` body signed with a published test
secret, plus a rotation header (two `v1` entries) and a tampered one.
