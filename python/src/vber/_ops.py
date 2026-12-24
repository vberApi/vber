"""Multi-step operations written once for the sync and the async client (see ``_http.drive``)."""

from __future__ import annotations

import hashlib
import os
import re
import time
from typing import Any, Callable, Dict, List, Optional, Tuple, Union
from urllib.parse import quote, urljoin, urlparse

from ._errors import APIError, DownloadError, FileRejectedError, NotFoundError, TaskFailedError, VberError, WaitTimeoutError
from ._http import Op, Request, Sleep, transient
from ._models import FileObject, Task
from ._outputs import OutputFile, SavedFile, extension_of_type

TERMINAL = frozenset({"succeeded", "failed", "canceled"})

POLL_GIVE_UP = 300.0
"""A wait ends with the last poll error when no poll was answered for this many seconds. Not an
option; the tests shorten it."""
POLL_MAX_DELAY = 30.0
"""The longest pause after a failed poll, in seconds."""


def enc(id: str) -> str:
    if not id:
        raise ValueError("an id is required")
    return quote(id, safe="")


def prefer_wait(wait: Optional[float], opts: Dict[str, Any], default_timeout: float) -> Dict[str, str]:
    """``Prefer: wait=N`` (1 ≤ N ≤ 60), stretching the call's timeout to cover the wait."""
    if not wait or wait <= 0:
        return {}
    n = min(60, max(1, int(round(wait))))
    opts["timeout"] = max(opts.get("timeout") or default_timeout, n + 15)
    return {"prefer": f"wait={n}"}


OnUpdate = Optional[Callable[[Task], Any]]
"""Called with every task state a wait sees (the first one included); an exception it raises ends
the wait with it."""


def wait_task(
    task: Union[str, Task], *, timeout: float, poll_interval: float, max_poll_interval: float, opts: Dict[str, Any], on_update: OnUpdate = None
) -> Op:
    """Polls until the task is terminal. A poll that fails for a passing reason does not end the wait
    unless none was answered for ``POLL_GIVE_UP``; every error raised here carries the task's ID."""
    answered = time.monotonic()
    deadline = answered + timeout
    id = task.id if isinstance(task, Task) else task
    current: Optional[Task] = task if isinstance(task, Task) else None
    failure: Optional[VberError] = None
    if current is not None and on_update is not None:
        on_update(current)
    interval = max(0.1, poll_interval)
    while current is None or current.status not in TERMINAL:
        give_up = answered + POLL_GIVE_UP
        if current is not None or failure is not None:
            now = time.monotonic()
            if now >= deadline:
                raise WaitTimeoutError(current or Task.from_dict({"id": id})) from failure
            pause = interval
            if failure is not None:
                retry_after = (failure.retry_after or 0.0) if isinstance(failure, APIError) else 0.0
                pause = max(0.0, min(max(interval, retry_after), POLL_MAX_DELAY, give_up - now))
            yield Sleep(min(pause, deadline - now))
            interval = min(max(max_poll_interval, poll_interval), interval * 1.5)
        try:
            seen: Task = yield Request("GET", f"/v1/tasks/{enc(id)}", cast=Task, options=opts, deadline=min(deadline, give_up))
        except VberError as e:
            e.task_id = id
            if not transient(e) or (give_up <= deadline and time.monotonic() >= give_up):
                raise
            failure = e
            continue
        answered = time.monotonic()
        failure = None
        current = seen
        if on_update is not None:
            on_update(current)
    return current


def run_task(
    body: Dict[str, Any],
    *,
    timeout: float,
    poll_interval: float,
    max_poll_interval: float,
    opts: Dict[str, Any],
    default_timeout: float,
    on_update: OnUpdate = None,
) -> Op:
    started = time.monotonic()
    create_opts = dict(opts)
    headers = prefer_wait(min(60.0, max(1.0, timeout)), create_opts, default_timeout)
    task: Task = yield Request("POST", "/v1/tasks", json=body, headers=headers, cast=Task, options=create_opts)
    if task.status in TERMINAL:
        if on_update is not None:
            on_update(task)
    else:
        get_opts = {k: v for k, v in opts.items() if k != "idempotency_key"}
        task = yield from wait_task(
            task,
            timeout=max(0.0, timeout - (time.monotonic() - started)),
            poll_interval=poll_interval,
            max_poll_interval=max_poll_interval,
            opts=get_opts,
            on_update=on_update,
        )
    if task.status != "succeeded":
        raise TaskFailedError(task)
    return task


def result_url(task: Task, index: int) -> str:
    if task.status != "succeeded":
        raise VberError(f"task {task.id} is {task.status}; only succeeded tasks have results")
    urls = task.output_urls()
    if index >= len(urls) or index < 0:
        raise VberError(f"task {task.id} has no result file at index {index}")
    return check_url(urls[index])


def check_url(url: str) -> str:
    if urlparse(url).scheme not in ("http", "https"):
        raise VberError(f"refusing to download a non-HTTP URL: {url}")
    return url


def download_task(task: Union[str, Task], *, index: int, save_to: Any, opts: Dict[str, Any]) -> Op:
    t: Task = task if isinstance(task, Task) else (yield Request("GET", f"/v1/tasks/{enc(task)}", cast=Task, options=opts))
    url = result_url(t, index)
    kind = "none" if save_to is not None else "binary"
    return (yield Request("GET", url, external=True, kind=kind, save_to=save_to, options=opts))


class _AlreadyThere(Exception):
    """The file named once its content type was known is on disk already."""


def download_all(task: Union[str, Task], directory: Any, *, opts: Dict[str, Any]) -> Op:
    t: Task = task if isinstance(task, Task) else (yield Request("GET", f"/v1/tasks/{enc(task)}", cast=Task, options=opts))
    files = t.output_files()
    if t.status != "succeeded" or not files:
        raise VberError(f"task {t.id} is {t.status}; only succeeded tasks have results" if t.status != "succeeded" else f"task {t.id} has no result files" + (": they have expired" if t.output_expired else ""))
    if not re.fullmatch(r"[A-Za-z0-9_-]+", t.id):
        raise VberError(f"not a task id: {t.id!r}")
    folder = os.path.join(os.fspath(directory), t.id)
    os.makedirs(folder, exist_ok=True)

    def save(f: OutputFile) -> Op:
        path = os.path.join(folder, f.filename)

        def named(content_type: Optional[str]) -> str:
            nonlocal path
            path += extension_of_type(content_type)
            if os.path.isfile(path):
                raise _AlreadyThere
            return path

        if os.path.isfile(path):
            return SavedFile(f, path, os.path.getsize(path), True)
        try:
            written = yield Request("GET", check_url(f.url), external=True, kind="none", save_to=path if f.format else named, options=opts)
        except _AlreadyThere:
            return SavedFile(f, path, os.path.getsize(path), True)
        return SavedFile(f, path, written, False)

    saved: List[SavedFile] = []
    failed: List[Tuple[OutputFile, Exception]] = []
    renewable = True
    for i in range(len(files)):
        try:
            try:
                saved.append((yield from save(files[i])))
            except APIError as e:
                # A signed link lives shorter than its file: reading the task again gives a new one.
                if e.status not in (403, 404, 410) or not renewable:
                    raise
                try:
                    current: Task = yield Request("GET", f"/v1/tasks/{enc(t.id)}", cast=Task, options=opts)
                except VberError:
                    raise e from None
                fresh = {f.filename: f for f in current.output_files()}
                old, files = files[i], [fresh.get(f.filename, f) for f in files]
                renewable = files[i].url != old.url
                if not renewable:
                    raise
                saved.append((yield from save(files[i])))
        except (VberError, OSError) as e:
            failed.append((files[i], e))
    if failed:
        raise DownloadError(t.id, saved, failed)
    return saved


def _follow(location: str, *, save_to: Any, base_url: str, opts: Dict[str, Any]) -> Op:
    """Downloads what a content endpoint redirected to, as a storage transfer: no API key."""
    url = check_url(urljoin(base_url + "/", location))
    kind = "none" if save_to is not None else "binary"
    return (yield Request("GET", url, external=True, kind=kind, save_to=save_to, options=opts))


def download_video(id: str, *, variant: Optional[str], save_to: Any, base_url: str, opts: Dict[str, Any]) -> Op:
    location, _ = yield Request(
        "GET",
        f"/v1/videos/{enc(id)}/content",
        query={"variant": variant if variant and variant != "video" else None},
        kind="redirect",
        options=opts,
    )
    if not location:
        raise NotFoundError("no file for this video", status=404)
    return (yield from _follow(location, save_to=save_to, base_url=base_url, opts=opts))


def download_file(id: str, *, save_to: Any, base_url: str, opts: Dict[str, Any]) -> Op:
    try:
        location, status = yield Request("GET", f"/v1/files/{enc(id)}/content", kind="redirect", options=opts)
    except NotFoundError as e:
        if e.code is not None:
            raise  # the API's own error envelope says why
        raise NotFoundError("no content for this file", status=404) from None
    if not location:
        raise VberError(f"expected a redirect to the file, got HTTP {status}")
    return (yield from _follow(location, save_to=save_to, base_url=base_url, opts=opts))


def upload_file(
    data: bytes,
    *,
    filename: str,
    content_type: str,
    wait_ready: bool,
    ready_timeout: float,
    opts: Dict[str, Any],
    purpose: Optional[str] = None,
    folder: Optional[str] = None,
    tags: Optional[List[str]] = None,
) -> Op:
    body: Dict[str, Any] = {"filename": filename, "content_type": content_type, "size": len(data), "sha256": hashlib.sha256(data).hexdigest()}
    if purpose is not None:
        body["purpose"] = purpose
    if folder is not None:
        body["folder"] = folder
    if tags is not None:
        body["tags"] = list(tags)
    file: FileObject = yield Request("POST", "/v1/files", json=body, cast=FileObject, options=opts)
    if file.upload is not None:
        put_opts = {k: v for k, v in opts.items() if k in ("timeout", "max_retries")}
        # The HTTP stack sets the transport headers itself; a pre-signed upload must not override them.
        headers = {k: v for k, v in file.upload.headers.items() if k.lower() not in ("host", "content-length", "connection", "expect", "upgrade", "transfer-encoding")}
        yield Request(file.upload.method, file.upload.url, content=data, headers=headers, external=True, kind="none", options=put_opts)
    elif purpose != "library":
        raise VberError("the file has no upload instructions")
    elif file.status == "ready":
        # The library already holds these bytes: there is nothing to send.
        return file
    if not wait_ready:
        return file
    get_opts = {k: v for k, v in opts.items() if k != "idempotency_key"}
    deadline = time.monotonic() + ready_timeout
    interval = 0.25
    while True:
        current: FileObject = yield Request("GET", f"/v1/files/{enc(file.id)}", cast=FileObject, options=get_opts)
        if current.status == "ready":
            return current
        if current.status == "rejected":
            raise FileRejectedError(f"file {current.id} was rejected by validation")
        if time.monotonic() > deadline:
            raise VberError(f"file {current.id} is still {current.status} after the wait")
        yield Sleep(interval)
        interval = min(2.0, interval * 2)
