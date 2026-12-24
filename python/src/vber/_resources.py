"""API resources, in a sync and an async flavour sharing every request description."""

from __future__ import annotations

import json
from typing import TYPE_CHECKING, Any, Callable, Dict, List, Literal, Optional, Union, cast

from typing_extensions import Unpack

from . import _ops
from ._http import BinaryResponse, Request
from ._models import (
    Account,
    ChatCompletion,
    ChatCompletionChunk,
    EmbeddingsResponse,
    FileDeleted,
    FileList,
    FileObject,
    FileUsage,
    ImagesResponse,
    Message,
    ModelDetail,
    ModelList,
    Quote,
    Response,
    StreamEvent,
    Task,
    TaskList,
    TranscriptionResponse,
    Video,
    VideoDeleted,
    VideoList,
)
from ._outputs import SavedFile
from ._pagination import AsyncPage, SyncPage
from ._streaming import AsyncChatCompletionStream, AsyncStream, ChatCompletionStream, Stream
from ._types import (
    ChatCompletionCreateParams,
    EmbeddingCreateParams,
    FileCreateParams,
    FileInput,
    FileListParams,
    FileUpdateParams,
    ImageEditParams,
    ImageGenerateParams,
    MessageCreateParams,
    RequestOptions,
    ResponseCreateParams,
    SpeechCreateParams,
    TaskCreateParams,
    TaskListParams,
    TranscriptionCreateParams,
    VideoCreateParams,
    VideoListParams,
    is_file,
    split,
    to_file,
)

if TYPE_CHECKING:
    from ._client import AsyncVber, Vber

enc = _ops.enc

# ---- request descriptions (shared) --------------------------------------------------------------


def _post(path: str, params: Dict[str, Any], cast: Any, **kw: Any) -> Request:
    body, opts = split(params)
    return Request("POST", path, json=body, cast=cast, options=opts, **kw)


def _quote(path: str, params: Dict[str, Any]) -> Request:
    body, opts = split(params)
    return Request("POST", path, json={**body, "dry_run": True}, cast=Quote, options=opts)


def _stream(path: str, params: Dict[str, Any], cls: Any, wrapper: Any) -> Request:
    body, opts = split(params)
    return Request(
        "POST", path, json={**body, "stream": True}, kind="stream", stream_cls=cls, stream_wrapper=wrapper, headers={"accept": "text/event-stream"}, options=opts
    )


def _multipart(path: str, params: Dict[str, Any], file_fields: Dict[str, Any], cast: Any, kind: str = "json") -> Request:
    body, opts = split(params)
    files: List[Any] = []
    for name, value in file_fields.items():
        for i, v in enumerate(value if isinstance(value, list) else [value]):
            files.append((name, to_file(v, f"{name}-{i + 1}")))
    data: Dict[str, str] = {}
    for k, v in {**body, **(opts.pop("extra_body", None) or {})}.items():
        if k in file_fields:
            continue
        data[k] = ("true" if v else "false") if isinstance(v, bool) else (v if isinstance(v, str) else json.dumps(v) if isinstance(v, (dict, list)) else str(v))
    return Request("POST", path, data=data, files=files, cast=cast, kind=kind, options=opts)


def _image_edit(params: Dict[str, Any]) -> Request:
    image, mask = params.get("image"), params.get("mask")
    images = image if isinstance(image, list) else [image]
    binary = any(not isinstance(i, str) and is_file(i) for i in images) or (mask is not None and not isinstance(mask, str) and is_file(mask))
    if not binary:
        return _post("/v1/images/edits", params, ImagesResponse)
    fields: Dict[str, Any] = {"image": images}
    if mask is not None:
        fields["mask"] = mask
    return _multipart("/v1/images/edits", params, fields, ImagesResponse)


def _transcription(params: Dict[str, Any]) -> Request:
    text = params.get("response_format") in ("text", "srt", "vtt")
    return _multipart("/v1/audio/transcriptions", params, {"file": params["file"]}, None if text else TranscriptionResponse, kind="text" if text else "json")


def _video_create(params: Dict[str, Any], wait: Optional[float], default_timeout: float) -> Request:
    ref = params.get("input_reference")
    if ref is not None and not isinstance(ref, (str, dict)) and is_file(ref):
        req = _multipart("/v1/videos", params, {"input_reference": ref}, Video)
    else:
        req = _post("/v1/videos", params, Video)
    req.headers = _ops.prefer_wait(wait, req.options, default_timeout)
    return req


def _task_create(params: Dict[str, Any], wait: Optional[float], default_timeout: float) -> Request:
    req = _post("/v1/tasks", params, Task)
    req.headers = _ops.prefer_wait(wait, req.options, default_timeout)
    return req


def _get(path: str, cast: Any, opts: RequestOptions, query: Optional[Dict[str, Any]] = None) -> Request:
    return Request("GET", path, query=query, cast=cast, options=dict(opts))


# ---- sync ---------------------------------------------------------------------------------------


class _Sync:
    def __init__(self, client: "Vber") -> None:
        self._client = client

    def _do(self, req: Request) -> Any:
        return self._client._transport.execute(req)

    def _drive(self, op: Any) -> Any:
        from ._http import drive

        return drive(self._client._transport, op)


class Models(_Sync):
    def list(self, *, modality: Optional[str] = None, task_type: Optional[str] = None, locale: Optional[str] = None, **opts: Unpack[RequestOptions]) -> ModelList:
        """The model catalogue with prices (your account's prices when a key is set)."""
        return self._do(Request("GET", "/v1/models", query={"modality": modality, "task_type": task_type, "locale": locale}, cast=ModelList, options=dict(opts)))

    def retrieve(self, id: str, *, locale: Optional[str] = None, **opts: Unpack[RequestOptions]) -> ModelDetail:
        return self._do(_get(f"/v1/models/{enc(id)}", ModelDetail, opts, {"locale": locale}))


class Completions(_Sync):
    def create(self, **params: Unpack[ChatCompletionCreateParams]) -> ChatCompletion:
        return self._do(_post("/v1/chat/completions", dict(params), ChatCompletion))

    def stream(self, **params: Unpack[ChatCompletionCreateParams]) -> ChatCompletionStream:
        """Streams the completion; ``final_completion()`` joins it, ``usage`` holds the cost."""
        return self._do(_stream("/v1/chat/completions", dict(params), ChatCompletionChunk, ChatCompletionStream))

    def quote(self, **params: Unpack[ChatCompletionCreateParams]) -> Quote:
        """Prices the request (``dry_run``) without running or charging it."""
        return self._do(_quote("/v1/chat/completions", dict(params)))


class Chat(_Sync):
    def __init__(self, client: "Vber") -> None:
        super().__init__(client)
        self.completions = Completions(client)


class Embeddings(_Sync):
    def create(self, **params: Unpack[EmbeddingCreateParams]) -> EmbeddingsResponse:
        return self._do(_post("/v1/embeddings", dict(params), EmbeddingsResponse))

    def quote(self, **params: Unpack[EmbeddingCreateParams]) -> Quote:
        return self._do(_quote("/v1/embeddings", dict(params)))


class Images(_Sync):
    def generate(self, **params: Unpack[ImageGenerateParams]) -> ImagesResponse:
        return self._do(_post("/v1/images/generations", dict(params), ImagesResponse))

    def quote(self, **params: Unpack[ImageGenerateParams]) -> Quote:
        return self._do(_quote("/v1/images/generations", dict(params)))

    def edit(self, **params: Unpack[ImageEditParams]) -> ImagesResponse:
        """URLs go as JSON; bytes, paths or file objects go as multipart."""
        return self._do(_image_edit(dict(params)))


class Speech(_Sync):
    def create(self, **params: Unpack[SpeechCreateParams]) -> BinaryResponse:
        """The audio bytes; the charge is ``result.meta.cost`` (``X-Cost``)."""
        body, opts = split(dict(params))
        return self._do(Request("POST", "/v1/audio/speech", json=body, kind="binary", headers={"accept": "audio/*"}, options=opts))

    def quote(self, **params: Unpack[SpeechCreateParams]) -> Quote:
        return self._do(_quote("/v1/audio/speech", dict(params)))


class Transcriptions(_Sync):
    def create(self, **params: Unpack[TranscriptionCreateParams]) -> Union[TranscriptionResponse, str]:
        """``text`` / ``srt`` / ``vtt`` formats return the plain text."""
        return self._do(_transcription(dict(params)))


class Audio(_Sync):
    def __init__(self, client: "Vber") -> None:
        super().__init__(client)
        self.speech = Speech(client)
        self.transcriptions = Transcriptions(client)


class Tasks(_Sync):
    def create(self, *, wait: Optional[float] = None, **params: Unpack[TaskCreateParams]) -> Task:
        """Creates a task. It starts at once when its concurrency pool has a free slot; otherwise it is
        accepted as ``queued`` with a ``queue_position`` and starts in order. A full queue raises
        ``QueueFullError`` (nothing created or charged). ``wait`` (seconds, ≤ 60) sends ``Prefer: wait=N``."""
        return self._do(_task_create(dict(params), wait, self._client._config.timeout))

    def quote(self, **params: Unpack[TaskCreateParams]) -> Quote:
        """The amount that would be authorized (``dry_run``); nothing runs or is charged."""
        return self._do(_quote("/v1/tasks", dict(params)))

    def retrieve(self, id: str, **opts: Unpack[RequestOptions]) -> Task:
        return self._do(_get(f"/v1/tasks/{enc(id)}", Task, opts))

    def list(self, **params: Unpack[TaskListParams]) -> SyncPage[Task]:
        """Newest first; iterate the page to walk every following page."""
        res: TaskList = self._do(_get("/v1/tasks", TaskList, {}, dict(params)))
        return SyncPage(res.data, res.next_cursor, lambda c: self.list(**cast(TaskListParams, {**params, "cursor": c})), res.meta)

    def cancel(self, id: str, **opts: Unpack[RequestOptions]) -> Task:
        """Cancels a task that is still ``queued``: it never starts, its authorized amount is released
        in full and nothing is charged; returns the ``canceled`` task (also when it was canceled
        already). A task that has started (``processing``) or finished raises
        ``TaskNotCancellableError`` and is not affected."""
        return self._do(Request("POST", f"/v1/tasks/{enc(id)}/cancel", cast=Task, options=dict(opts)))

    def wait(
        self,
        task: Union[str, Task],
        *,
        max_wait: float = 600,
        poll_interval: float = 1,
        max_poll_interval: float = 10,
        on_update: Optional[Callable[[Task], Any]] = None,
        **opts: Unpack[RequestOptions],
    ) -> Task:
        """Polls until the task is terminal (``succeeded``, ``failed`` or ``canceled``). A ``queued`` task
        is waited for like a running one; ``on_update`` is called with every state seen (show its
        ``queue_position``). After ``max_wait`` seconds it raises ``WaitTimeoutError`` and the task
        carries on (cancel it if it is no longer wanted: free while queued)."""
        return self._drive(
            _ops.wait_task(task, timeout=max_wait, poll_interval=poll_interval, max_poll_interval=max_poll_interval, opts=dict(opts), on_update=on_update)
        )

    def run(
        self,
        *,
        max_wait: float = 600,
        poll_interval: float = 1,
        max_poll_interval: float = 10,
        on_update: Optional[Callable[[Task], Any]] = None,
        **params: Unpack[TaskCreateParams],
    ) -> Task:
        """Creates the task and returns it once ``succeeded`` (``Prefer: wait``, then polling;
        ``on_update`` sees every state, a queued one with its ``queue_position``).

        Raises ``TaskFailedError`` for ``failed`` / ``canceled`` (``code == "queue_timeout"`` when it
        never started: not charged) and ``WaitTimeoutError`` after ``max_wait`` seconds, leaving the
        task running or queued.
        """
        body, opts = split(dict(params))
        return self._drive(
            _ops.run_task(
                body,
                timeout=max_wait,
                poll_interval=poll_interval,
                max_poll_interval=max_poll_interval,
                opts=opts,
                default_timeout=self._client._config.timeout,
                on_update=on_update,
            )
        )

    def download(self, task: Union[str, Task], *, index: int = 0, **opts: Unpack[RequestOptions]) -> BinaryResponse:
        """A result file of a succeeded task (``index`` into ``task.output_files()``); the key never reaches the CDN."""
        return self._drive(_ops.download_task(task, index=index, save_to=None, opts=dict(opts)))

    def download_to(self, task: Union[str, Task], path: Any, *, index: int = 0, **opts: Unpack[RequestOptions]) -> int:
        """Streams a result file to ``path`` without buffering it; returns the bytes written."""
        return self._drive(_ops.download_task(task, index=index, save_to=path, opts=dict(opts)))

    def download_all(self, task: Union[str, Task], directory: Any, **opts: Unpack[RequestOptions]) -> List[SavedFile]:
        """Streams every result file of a succeeded task into ``directory/<task id>/``, under the
        names of ``task.output_files()``. A file already there is kept, so a second call fetches only
        what is missing; a link that has expired is renewed. ``DownloadError`` when a file could not
        be saved: the others are kept."""
        return self._drive(_ops.download_all(task, directory, opts=dict(opts)))


class Videos(_Sync):
    def create(self, *, wait: Optional[float] = None, **params: Unpack[VideoCreateParams]) -> Video:
        return self._do(_video_create(dict(params), wait, self._client._config.timeout))

    def quote(self, **params: Unpack[VideoCreateParams]) -> Quote:
        return self._do(_quote("/v1/videos", dict(params)))

    def retrieve(self, id: str, **opts: Unpack[RequestOptions]) -> Video:
        return self._do(_get(f"/v1/videos/{enc(id)}", Video, opts))

    def list(self, **params: Unpack[VideoListParams]) -> SyncPage[Video]:
        res: VideoList = self._do(_get("/v1/videos", VideoList, {}, dict(params)))
        return SyncPage(res.data, res.last_id if res.has_more else None, lambda a: self.list(**cast(VideoListParams, {**params, "after": a})), res.meta)

    def delete(self, id: str, **opts: Unpack[RequestOptions]) -> VideoDeleted:
        """Deletes a finished video's files, or cancels one still ``queued`` (not charged). A video that
        has started (``in_progress``) raises ``TaskNotCancellableError`` until it completes."""
        return self._do(Request("DELETE", f"/v1/videos/{enc(id)}", cast=VideoDeleted, options=dict(opts)))

    def download_content(self, id: str, *, variant: Optional[str] = None, **opts: Unpack[RequestOptions]) -> BinaryResponse:
        """The MP4 (or ``variant="thumbnail"``); the redirect is followed without the API key."""
        return self._drive(_ops.download_video(id, variant=variant, save_to=None, base_url=self._client.base_url, opts=dict(opts)))


class Files(_Sync):
    def create(self, **params: Unpack[FileCreateParams]) -> FileObject:
        """Registers a file and returns its pre-signed upload instructions (``upload``). With
        ``purpose="library"`` (which needs ``sha256``) a file the library already holds comes back as
        it is, without ``upload``: there is nothing to send."""
        return self._do(_post("/v1/files", dict(params), FileObject))

    def retrieve(self, id: str, **opts: Unpack[RequestOptions]) -> FileObject:
        return self._do(_get(f"/v1/files/{enc(id)}", FileObject, opts))

    def list(self, **params: Unpack[FileListParams]) -> SyncPage[FileObject]:
        """The asset library, newest first; iterate the page to walk every following page."""
        res: FileList = self._do(_get("/v1/files", FileList, {}, dict(params)))
        return SyncPage(res.data, res.next_cursor, lambda c: self.list(**cast(FileListParams, {**params, "cursor": c})), res.meta)

    def update(self, id: str, **params: Unpack[FileUpdateParams]) -> FileObject:
        """Renames, moves (``folder``; ``""`` is the top level) or re-tags a library file; only the
        members given are changed."""
        body, opts = split(dict(params))
        return self._do(Request("PATCH", f"/v1/files/{enc(id)}", json=body, cast=FileObject, options=opts))

    def delete(self, id: str, **opts: Unpack[RequestOptions]) -> FileDeleted:
        """Deletes a file and its content at once."""
        return self._do(Request("DELETE", f"/v1/files/{enc(id)}", cast=FileDeleted, options=dict(opts)))

    def usage(self, **opts: Unpack[RequestOptions]) -> FileUsage:
        """What the asset library holds against what it may hold, with its folders, and whether the
        account has opened it (``enabled``). While it is not open, ``min_paid`` is the total the account
        must have paid before it can open it (``"0.0000"``: no condition), ``paid`` what it has paid so
        far and ``eligible`` whether :meth:`enable` would succeed now."""
        return self._do(_get("/v1/files/usage", FileUsage, opts))

    def enable(self, **opts: Unpack[RequestOptions]) -> FileUsage:
        """Opens the account's asset library; nothing can be added to it before. Done once per account
        and free; opening an open library changes nothing. An account that has not paid ``min_paid`` in
        total yet is refused with a ``BadRequestError`` (``invalid_parameter``) whose message names both
        amounts. ``upload`` never opens the library for you."""
        return self._do(Request("POST", "/v1/files/enable", cast=FileUsage, options=dict(opts)))

    def download_content(self, id: str, **opts: Unpack[RequestOptions]) -> BinaryResponse:
        """The content of a library file; the redirect is followed without the API key."""
        return self._drive(_ops.download_file(id, save_to=None, base_url=self._client.base_url, opts=dict(opts)))

    def upload(
        self,
        file: FileInput,
        *,
        content_type: Optional[str] = None,
        filename: Optional[str] = None,
        wait_ready: bool = True,
        ready_timeout: float = 60,
        purpose: Optional[Literal["input", "library"]] = None,
        folder: Optional[str] = None,
        tags: Optional[List[str]] = None,
        **opts: Unpack[RequestOptions],
    ) -> FileObject:
        """Registers (with SHA-256), PUTs the bytes to the pre-signed URL (no key) and waits until
        ``ready``. Pass ``file.url`` (or ``file.id``) to any URL input parameter. With
        ``purpose="library"`` the file is kept until it is deleted (``folder`` and ``tags`` place it),
        and bytes the library already holds are not sent again: that file is returned."""
        name, data, guessed = to_file(file, filename or "file")
        ctype = content_type or guessed
        if not ctype:
            raise ValueError("files.upload needs content_type= (e.g. 'image/png')")
        return self._drive(
            _ops.upload_file(
                data,
                filename=filename or name,
                content_type=ctype,
                wait_ready=wait_ready,
                ready_timeout=ready_timeout,
                opts=dict(opts),
                purpose=purpose,
                folder=folder,
                tags=tags,
            )
        )

class AccountResource(_Sync):
    def retrieve(self, **opts: Unpack[RequestOptions]) -> Account:
        """Balance, available amount, every concurrency pool with what is in use and queued, and the
        calling key's limits."""
        return self._do(_get("/v1/account", Account, opts))


class Messages(_Sync):
    """Anthropic Messages-compatible endpoint."""

    def create(self, **params: Unpack[MessageCreateParams]) -> Message:
        return self._do(_post("/v1/messages", dict(params), Message))

    def stream(self, **params: Unpack[MessageCreateParams]) -> Stream[StreamEvent]:
        return self._do(_stream("/v1/messages", dict(params), StreamEvent, Stream))

    def quote(self, **params: Unpack[MessageCreateParams]) -> Quote:
        return self._do(_quote("/v1/messages", dict(params)))


class Responses(_Sync):
    """OpenAI Responses-compatible endpoint (stateless)."""

    def create(self, **params: Unpack[ResponseCreateParams]) -> Response:
        return self._do(_post("/v1/responses", dict(params), Response))

    def stream(self, **params: Unpack[ResponseCreateParams]) -> Stream[StreamEvent]:
        return self._do(_stream("/v1/responses", dict(params), StreamEvent, Stream))

    def quote(self, **params: Unpack[ResponseCreateParams]) -> Quote:
        return self._do(_quote("/v1/responses", dict(params)))


# ---- async --------------------------------------------------------------------------------------


class _Async:
    def __init__(self, client: "AsyncVber") -> None:
        self._client = client

    async def _do(self, req: Request) -> Any:
        return await self._client._transport.execute(req)

    async def _drive(self, op: Any) -> Any:
        from ._http import adrive

        return await adrive(self._client._transport, op)


class AsyncModels(_Async):
    async def list(self, *, modality: Optional[str] = None, task_type: Optional[str] = None, locale: Optional[str] = None, **opts: Unpack[RequestOptions]) -> ModelList:
        return await self._do(Request("GET", "/v1/models", query={"modality": modality, "task_type": task_type, "locale": locale}, cast=ModelList, options=dict(opts)))

    async def retrieve(self, id: str, *, locale: Optional[str] = None, **opts: Unpack[RequestOptions]) -> ModelDetail:
        return await self._do(_get(f"/v1/models/{enc(id)}", ModelDetail, opts, {"locale": locale}))


class AsyncCompletions(_Async):
    async def create(self, **params: Unpack[ChatCompletionCreateParams]) -> ChatCompletion:
        return await self._do(_post("/v1/chat/completions", dict(params), ChatCompletion))

    async def stream(self, **params: Unpack[ChatCompletionCreateParams]) -> AsyncChatCompletionStream:
        return await self._do(_stream("/v1/chat/completions", dict(params), ChatCompletionChunk, AsyncChatCompletionStream))

    async def quote(self, **params: Unpack[ChatCompletionCreateParams]) -> Quote:
        return await self._do(_quote("/v1/chat/completions", dict(params)))


class AsyncChat(_Async):
    def __init__(self, client: "AsyncVber") -> None:
        super().__init__(client)
        self.completions = AsyncCompletions(client)


class AsyncEmbeddings(_Async):
    async def create(self, **params: Unpack[EmbeddingCreateParams]) -> EmbeddingsResponse:
        return await self._do(_post("/v1/embeddings", dict(params), EmbeddingsResponse))

    async def quote(self, **params: Unpack[EmbeddingCreateParams]) -> Quote:
        return await self._do(_quote("/v1/embeddings", dict(params)))


class AsyncImages(_Async):
    async def generate(self, **params: Unpack[ImageGenerateParams]) -> ImagesResponse:
        return await self._do(_post("/v1/images/generations", dict(params), ImagesResponse))

    async def quote(self, **params: Unpack[ImageGenerateParams]) -> Quote:
        return await self._do(_quote("/v1/images/generations", dict(params)))

    async def edit(self, **params: Unpack[ImageEditParams]) -> ImagesResponse:
        return await self._do(_image_edit(dict(params)))


class AsyncSpeech(_Async):
    async def create(self, **params: Unpack[SpeechCreateParams]) -> BinaryResponse:
        body, opts = split(dict(params))
        return await self._do(Request("POST", "/v1/audio/speech", json=body, kind="binary", headers={"accept": "audio/*"}, options=opts))

    async def quote(self, **params: Unpack[SpeechCreateParams]) -> Quote:
        return await self._do(_quote("/v1/audio/speech", dict(params)))


class AsyncTranscriptions(_Async):
    async def create(self, **params: Unpack[TranscriptionCreateParams]) -> Union[TranscriptionResponse, str]:
        return await self._do(_transcription(dict(params)))


class AsyncAudio(_Async):
    def __init__(self, client: "AsyncVber") -> None:
        super().__init__(client)
        self.speech = AsyncSpeech(client)
        self.transcriptions = AsyncTranscriptions(client)


class AsyncTasks(_Async):
    async def create(self, *, wait: Optional[float] = None, **params: Unpack[TaskCreateParams]) -> Task:
        return await self._do(_task_create(dict(params), wait, self._client._config.timeout))

    async def quote(self, **params: Unpack[TaskCreateParams]) -> Quote:
        return await self._do(_quote("/v1/tasks", dict(params)))

    async def retrieve(self, id: str, **opts: Unpack[RequestOptions]) -> Task:
        return await self._do(_get(f"/v1/tasks/{enc(id)}", Task, opts))

    async def list(self, **params: Unpack[TaskListParams]) -> AsyncPage[Task]:
        res: TaskList = await self._do(_get("/v1/tasks", TaskList, {}, dict(params)))
        return AsyncPage(res.data, res.next_cursor, lambda c: self.list(**cast(TaskListParams, {**params, "cursor": c})), res.meta)

    async def cancel(self, id: str, **opts: Unpack[RequestOptions]) -> Task:
        """See ``Tasks.cancel``: only a ``queued`` task can be canceled (free); otherwise ``TaskNotCancellableError``."""
        return await self._do(Request("POST", f"/v1/tasks/{enc(id)}/cancel", cast=Task, options=dict(opts)))

    async def wait(
        self,
        task: Union[str, Task],
        *,
        max_wait: float = 600,
        poll_interval: float = 1,
        max_poll_interval: float = 10,
        on_update: Optional[Callable[[Task], Any]] = None,
        **opts: Unpack[RequestOptions],
    ) -> Task:
        """See ``Tasks.wait``; ``on_update`` is a plain (not async) callable."""
        return await self._drive(
            _ops.wait_task(task, timeout=max_wait, poll_interval=poll_interval, max_poll_interval=max_poll_interval, opts=dict(opts), on_update=on_update)
        )

    async def run(
        self,
        *,
        max_wait: float = 600,
        poll_interval: float = 1,
        max_poll_interval: float = 10,
        on_update: Optional[Callable[[Task], Any]] = None,
        **params: Unpack[TaskCreateParams],
    ) -> Task:
        """See ``Tasks.run``; ``on_update`` is a plain (not async) callable."""
        body, opts = split(dict(params))
        return await self._drive(
            _ops.run_task(
                body,
                timeout=max_wait,
                poll_interval=poll_interval,
                max_poll_interval=max_poll_interval,
                opts=opts,
                default_timeout=self._client._config.timeout,
                on_update=on_update,
            )
        )

    async def download(self, task: Union[str, Task], *, index: int = 0, **opts: Unpack[RequestOptions]) -> BinaryResponse:
        return await self._drive(_ops.download_task(task, index=index, save_to=None, opts=dict(opts)))

    async def download_to(self, task: Union[str, Task], path: Any, *, index: int = 0, **opts: Unpack[RequestOptions]) -> int:
        return await self._drive(_ops.download_task(task, index=index, save_to=path, opts=dict(opts)))

    async def download_all(self, task: Union[str, Task], directory: Any, **opts: Unpack[RequestOptions]) -> List[SavedFile]:
        """See ``Tasks.download_all``."""
        return await self._drive(_ops.download_all(task, directory, opts=dict(opts)))


class AsyncVideos(_Async):
    async def create(self, *, wait: Optional[float] = None, **params: Unpack[VideoCreateParams]) -> Video:
        return await self._do(_video_create(dict(params), wait, self._client._config.timeout))

    async def quote(self, **params: Unpack[VideoCreateParams]) -> Quote:
        return await self._do(_quote("/v1/videos", dict(params)))

    async def retrieve(self, id: str, **opts: Unpack[RequestOptions]) -> Video:
        return await self._do(_get(f"/v1/videos/{enc(id)}", Video, opts))

    async def list(self, **params: Unpack[VideoListParams]) -> AsyncPage[Video]:
        res: VideoList = await self._do(_get("/v1/videos", VideoList, {}, dict(params)))
        return AsyncPage(res.data, res.last_id if res.has_more else None, lambda a: self.list(**cast(VideoListParams, {**params, "after": a})), res.meta)

    async def delete(self, id: str, **opts: Unpack[RequestOptions]) -> VideoDeleted:
        return await self._do(Request("DELETE", f"/v1/videos/{enc(id)}", cast=VideoDeleted, options=dict(opts)))

    async def download_content(self, id: str, *, variant: Optional[str] = None, **opts: Unpack[RequestOptions]) -> BinaryResponse:
        return await self._drive(_ops.download_video(id, variant=variant, save_to=None, base_url=self._client.base_url, opts=dict(opts)))


class AsyncFiles(_Async):
    async def create(self, **params: Unpack[FileCreateParams]) -> FileObject:
        return await self._do(_post("/v1/files", dict(params), FileObject))

    async def retrieve(self, id: str, **opts: Unpack[RequestOptions]) -> FileObject:
        return await self._do(_get(f"/v1/files/{enc(id)}", FileObject, opts))

    async def list(self, **params: Unpack[FileListParams]) -> AsyncPage[FileObject]:
        res: FileList = await self._do(_get("/v1/files", FileList, {}, dict(params)))
        return AsyncPage(res.data, res.next_cursor, lambda c: self.list(**cast(FileListParams, {**params, "cursor": c})), res.meta)

    async def update(self, id: str, **params: Unpack[FileUpdateParams]) -> FileObject:
        body, opts = split(dict(params))
        return await self._do(Request("PATCH", f"/v1/files/{enc(id)}", json=body, cast=FileObject, options=opts))

    async def delete(self, id: str, **opts: Unpack[RequestOptions]) -> FileDeleted:
        return await self._do(Request("DELETE", f"/v1/files/{enc(id)}", cast=FileDeleted, options=dict(opts)))

    async def usage(self, **opts: Unpack[RequestOptions]) -> FileUsage:
        return await self._do(_get("/v1/files/usage", FileUsage, opts))

    async def enable(self, **opts: Unpack[RequestOptions]) -> FileUsage:
        return await self._do(Request("POST", "/v1/files/enable", cast=FileUsage, options=dict(opts)))

    async def download_content(self, id: str, **opts: Unpack[RequestOptions]) -> BinaryResponse:
        return await self._drive(_ops.download_file(id, save_to=None, base_url=self._client.base_url, opts=dict(opts)))

    async def upload(
        self,
        file: FileInput,
        *,
        content_type: Optional[str] = None,
        filename: Optional[str] = None,
        wait_ready: bool = True,
        ready_timeout: float = 60,
        purpose: Optional[Literal["input", "library"]] = None,
        folder: Optional[str] = None,
        tags: Optional[List[str]] = None,
        **opts: Unpack[RequestOptions],
    ) -> FileObject:
        name, data, guessed = to_file(file, filename or "file")
        ctype = content_type or guessed
        if not ctype:
            raise ValueError("files.upload needs content_type= (e.g. 'image/png')")
        return await self._drive(
            _ops.upload_file(
                data,
                filename=filename or name,
                content_type=ctype,
                wait_ready=wait_ready,
                ready_timeout=ready_timeout,
                opts=dict(opts),
                purpose=purpose,
                folder=folder,
                tags=tags,
            )
        )

class AsyncAccountResource(_Async):
    async def retrieve(self, **opts: Unpack[RequestOptions]) -> Account:
        return await self._do(_get("/v1/account", Account, opts))


class AsyncMessages(_Async):
    async def create(self, **params: Unpack[MessageCreateParams]) -> Message:
        return await self._do(_post("/v1/messages", dict(params), Message))

    async def stream(self, **params: Unpack[MessageCreateParams]) -> AsyncStream[StreamEvent]:
        return await self._do(_stream("/v1/messages", dict(params), StreamEvent, AsyncStream))

    async def quote(self, **params: Unpack[MessageCreateParams]) -> Quote:
        return await self._do(_quote("/v1/messages", dict(params)))


class AsyncResponses(_Async):
    async def create(self, **params: Unpack[ResponseCreateParams]) -> Response:
        return await self._do(_post("/v1/responses", dict(params), Response))

    async def stream(self, **params: Unpack[ResponseCreateParams]) -> AsyncStream[StreamEvent]:
        return await self._do(_stream("/v1/responses", dict(params), StreamEvent, AsyncStream))

    async def quote(self, **params: Unpack[ResponseCreateParams]) -> Quote:
        return await self._do(_quote("/v1/responses", dict(params)))
