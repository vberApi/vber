# SDK fixtures

HTTP exchanges replayed by the unit suites of all six SDKs. Each `<name>.json` holds the `request`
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
demand), `error_429_queue_full` (a full queue needs 100 queued tasks), `error_503` (a real envelope
with a shortened `Retry-After`), `model_deprecated` (`model_retrieve` as a model being retired,
with `retires_at` and `replacement`), `error_404_model_retired` and
`error_404_model_retired_no_replacement` (that model after its end: `model_retired` with
`details.retired_at`, and `details.replacement` a model ID or `null`) and the asset library, written from the contract until it is
recorded: `file_create_library` (a library upload), `file_create_duplicate` (the same bytes again:
the existing file, no `upload`), `file_list`, `file_update`, `file_delete`, `file_content` (the 302
of a download), `file_usage`, `file_enable` (the account opens its library), `error_400_library_full`,
`error_400_library_not_open` (a library upload before that) and `error_400_library_not_eligible`
(opening it before the account has paid enough in total).

`webhook.json` is a signature vector: a real `task.succeeded` body signed with a published test
secret, plus a rotation header (two `v1` entries) and a tampered one.

`output_files.json` is no exchange: it lists task outputs (one file, a 3D result with textures, two
files of one role, a file named twice, unknown roles and formats, hostile file names, no `outputs`)
with the files each SDK must read from them, in order, and the names it must save them under. The two
complete sets (an OBJ, a glTF with its `.bin`) also have the `bodies` of their files and the
`references` that must hold in the folder they are saved to.
