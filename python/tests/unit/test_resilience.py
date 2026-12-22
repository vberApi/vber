"""Lost connections, failed polls and cut downloads (sdks/README.md, "One behaviour in every
language"), on the sync and the asyncio client."""

from __future__ import annotations

import asyncio
import json
import os
import socket
import stat
import threading
import time
from pathlib import Path
from typing import Any, Callable, Dict, Iterator, List, Optional

import httpx
import pytest

import vber
from conftest import KEY, fixture, respond
from vber import _ops

RUNNING = fixture("task_queued")["response"]["body"]
DONE = fixture("task_succeeded")["response"]["body"]
ID = RUNNING["id"]
CHUNK = b'data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[]}\n\n'


def ok(body: Any) -> httpx.Response:
    return respond({"status": 200, "headers": {}, "body": body})


def fail(status: int, code: str = "internal_error", headers: Optional[Dict[str, str]] = None, details: Any = None) -> httpx.Response:
    err = {"type": "api_error", "code": code, "message": "Nope.", "request_id": "req_x", "details": details}
    return respond({"status": status, "headers": headers or {}, "body": {"error": err}})


@pytest.fixture(params=["sync", "async"])
def call(request: pytest.FixtureRequest) -> Callable[..., Any]:
    """Runs ``use(client)`` on either client: ``call(use, handler=..., **client_options)`` answers
    from a handler, ``call(use, url=...)`` from a local server."""

    def run(use: Callable[[Any], Any], handler: Any = None, url: str = "http://api.test", **kw: Any) -> Any:
        if handler is not None:
            count = iter(range(10_000))
            kw.setdefault("max_retries", 0)
            transport = httpx.MockTransport(lambda r: handler(r, next(count)))
        if request.param == "sync":
            http = httpx.Client(transport=transport) if handler is not None else None
            with vber.Vber(api_key=KEY, base_url=url, http_client=http, **kw) as client:
                return use(client)

        async def main() -> Any:
            ahttp = httpx.AsyncClient(transport=transport) if handler is not None else None
            async with vber.AsyncVber(api_key=KEY, base_url=url, http_client=ahttp, **kw) as client:
                return await use(client)

        return asyncio.run(main())

    return run


class Server:
    """A local server whose ``script(n)`` gives the raw bytes of the n-th answer and whether the
    connection then stalls instead of closing."""

    def __init__(self, script: Callable[[int], Any]) -> None:
        self.requests: List[bytes] = []
        self.script = script
        self.open: List[socket.socket] = []
        self.sock = socket.create_server(("127.0.0.1", 0))
        self.url = f"http://127.0.0.1:{self.sock.getsockname()[1]}"
        threading.Thread(target=self._loop, daemon=True).start()

    def _loop(self) -> None:
        while True:
            try:
                conn, _ = self.sock.accept()
            except OSError:
                return
            data = b""
            while b"\r\n\r\n" not in data:
                data += conn.recv(65536)
            head, _, body = data.partition(b"\r\n\r\n")
            size = next((int(line.split(b":")[1]) for line in head.lower().split(b"\r\n") if line.startswith(b"content-length:")), 0)
            while len(body) < size:
                body += conn.recv(65536)
            self.requests.append(head)
            raw, stall = self.script(len(self.requests))
            conn.sendall(raw)
            if stall:
                self.open.append(conn)
            else:
                conn.close()

    def key(self, i: int) -> bytes:
        return next(line for line in self.requests[i].lower().split(b"\r\n") if line.startswith(b"idempotency-key:"))


def cut(body: bytes, status: int = 200, stall: bool = False) -> Any:
    return b"HTTP/1.1 %d X\r\nContent-Length: 5000\r\n\r\n%s" % (status, body), stall


def whole(body: Any) -> Any:
    raw = json.dumps(body).encode()
    return b"HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s" % (len(raw), raw), False


@pytest.fixture
def serve() -> Iterator[Callable[[Callable[[int], Any]], Server]]:
    servers: List[Server] = []

    def start(script: Callable[[int], Any]) -> Server:
        servers.append(Server(script))
        return servers[-1]

    yield start
    for s in servers:
        for conn in [*s.open, s.sock]:
            conn.close()


def run_task(**kw: Any) -> Callable[[Any], Any]:
    return lambda c: c.tasks.run(model="v", input={}, poll_interval=0.1, max_poll_interval=0.1, **kw)


def wait_task(**kw: Any) -> Callable[[Any], Any]:
    return lambda c: c.tasks.wait(ID, poll_interval=0.1, max_poll_interval=0.1, **kw)


def test_run_outlives_polls_that_fail_for_a_passing_reason(call) -> None:
    posts: List[str] = []

    def handler(r: httpx.Request, i: int) -> httpx.Response:
        if r.method == "POST":
            posts.append(r.url.path)
            return ok(RUNNING)
        if i == 1:
            raise httpx.ConnectError("refused")
        if i == 2:
            raise httpx.ReadTimeout("slow")
        bad = {3: fail(500), 4: fail(408), 5: fail(429, "rate_limit_exceeded"), 6: fail(502, "generation_failed")}
        return bad.get(i) or ok(DONE)

    seen: List[str] = []
    task = call(run_task(on_update=lambda t: seen.append(t.status)), handler)
    assert task.status == "succeeded" and len(posts) == 1 and seen == ["queued", "succeeded"]


def test_wait_by_id_survives_a_failed_first_poll(call) -> None:
    assert call(wait_task(), lambda r, i: fail(500) if i == 0 else ok(DONE)).status == "succeeded"


def test_a_failed_poll_waits_at_least_retry_after_at_most_the_cap(call, monkeypatch: pytest.MonkeyPatch) -> None:
    def busy(seconds: str) -> Callable[[httpx.Request, int], httpx.Response]:
        return lambda r, i: fail(503, "service_unavailable", {"Retry-After": seconds}) if i == 0 else ok(DONE)

    started = time.monotonic()
    call(wait_task(), busy("1"))
    assert time.monotonic() - started >= 0.95
    monkeypatch.setattr(_ops, "POLL_MAX_DELAY", 0.05)
    started = time.monotonic()
    call(wait_task(), busy("900"))
    assert time.monotonic() - started < 0.9


def test_a_wait_gives_up_when_nothing_was_answered_for_too_long(call, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(_ops, "POLL_GIVE_UP", 0.25)
    with pytest.raises(vber.InternalServerError) as ei:
        call(run_task(), lambda r, i: ok(RUNNING) if r.method == "POST" else fail(500))
    assert ei.value.task_id == ID and ID in str(ei.value) and ei.value.request_id == "req_x"
    # An answer starts the count again.
    assert call(wait_task(), lambda r, i: ok(DONE) if i == 8 else ok(RUNNING) if i % 2 else fail(500)).status == "succeeded"


def test_max_wait_still_ends_a_wait_whose_polls_fail(call) -> None:
    with pytest.raises(vber.WaitTimeoutError) as ei:
        call(run_task(max_wait=0.25), lambda r, i: ok(RUNNING) if r.method == "POST" else fail(500))
    assert ei.value.task_id == ID and ei.value.task.id == ID
    # Without any state seen the task has only its ID, and the cause says why.
    with pytest.raises(vber.WaitTimeoutError, match="no state") as e2:
        call(wait_task(max_wait=0.15), lambda r, i: fail(500))
    assert e2.value.task_id == ID and e2.value.task.id == ID
    assert isinstance(e2.value.__cause__, vber.InternalServerError)


@pytest.mark.parametrize(
    "answer, cls",
    [
        (lambda: fail(401, "invalid_api_key"), vber.AuthenticationError),
        (lambda: fail(404, "resource_not_found"), vber.NotFoundError),
        (lambda: fail(429, "concurrency_limit_exceeded", details={"limit": 0, "in_use": 0}), vber.RateLimitError),
    ],
)
def test_a_final_answer_to_a_poll_ends_the_wait_at_once(call, answer: Any, cls: Any) -> None:
    calls: List[int] = []

    def handler(r: httpx.Request, i: int) -> httpx.Response:
        calls.append(i)
        return ok(RUNNING) if r.method == "POST" else answer()

    with pytest.raises(cls) as ei:
        call(run_task(), handler)
    assert ei.value.task_id == ID and ID in str(ei.value) and len(calls) == 2


def test_task_id_only_where_a_task_is_known(call) -> None:
    with pytest.raises(vber.TaskFailedError) as ei:
        call(run_task(), lambda r, i: ok({**DONE, "status": "failed", "error": None}))
    assert ei.value.task_id == DONE["id"]
    with pytest.raises(vber.InternalServerError) as e2:
        call(lambda c: c.account.retrieve(), lambda r, i: fail(500))
    assert e2.value.task_id is None and str(e2.value) == "500 internal_error: Nope."


@pytest.mark.parametrize("status, stall", [(200, False), (200, True), (400, False)])
def test_a_cut_or_stalled_body_is_retried_with_the_same_key(call, serve, status: int, stall: bool) -> None:
    s = serve(lambda n: cut(b'{"object":"ta', status, stall) if n == 1 else whole(RUNNING))
    assert call(lambda c: c.tasks.create(model="v", input={}), url=s.url, timeout=0.3).id == ID
    assert len(s.requests) == 2 and s.key(0) == s.key(1)


def test_a_body_that_stays_cut_or_stalled(call, serve) -> None:
    s = serve(lambda n: cut(b"{"))
    with pytest.raises(vber.APIConnectionError):
        call(lambda c: c.account.retrieve(), url=s.url, max_retries=1)
    assert len(s.requests) == 2
    s = serve(lambda n: cut(b"{", stall=True))
    with pytest.raises(vber.APITimeoutError):
        call(lambda c: c.account.retrieve(), url=s.url, max_retries=0, timeout=0.1)


@pytest.mark.parametrize("stall", [False, True])
def test_a_cut_error_body_of_a_stream_is_retried(call, serve, stall: bool) -> None:
    s = serve(lambda n: cut(b'{"error"', 500, stall))
    with pytest.raises(vber.APITimeoutError if stall else vber.APIConnectionError):
        call(lambda c: c.chat.completions.stream(model="m", messages=[]), url=s.url, max_retries=1, timeout=0.2)
    assert len(s.requests) == 2 and s.key(0) == s.key(1)


@pytest.mark.parametrize("stall", [False, True])
def test_a_cut_stream_is_a_connection_error_and_not_retried(call, serve, stall: bool) -> None:
    s = serve(lambda n: cut(CHUNK, stall=stall))
    chunks: List[Any] = []

    def use(c: Any) -> Any:
        if isinstance(c, vber.Vber):
            for x in c.chat.completions.stream(model="m", messages=[]):
                chunks.append(x)
            return None

        async def main() -> None:
            async for x in await c.chat.completions.stream(model="m", messages=[]):
                chunks.append(x)

        return main()

    with pytest.raises(vber.APITimeoutError if stall else vber.APIConnectionError):
        call(use, url=s.url, timeout=0.2)
    assert len(chunks) == 1 and len(s.requests) == 1


def test_a_cut_download_is_not_retried_and_leaves_the_files_as_they_were(call, serve, tmp_path: Path) -> None:
    s = serve(lambda n: cut(b"partial"))
    task = vber.Task.from_dict({**DONE, "output": {"video_url": f"{s.url}/o.mp4"}})
    (tmp_path / "old.mp4").write_bytes(b"good")
    with pytest.raises(vber.APIConnectionError):
        call(lambda c: c.tasks.download(task), url=s.url)
    for name in ("new.mp4", "old.mp4"):
        with pytest.raises(vber.APIConnectionError):
            call(lambda c: c.tasks.download_to(task, tmp_path / name), url=s.url)
    assert len(s.requests) == 3
    assert os.listdir(tmp_path) == ["old.mp4"] and (tmp_path / "old.mp4").read_bytes() == b"good"


def test_saving_replaces_a_file_in_place(call, tmp_path: Path) -> None:
    task = vber.Task.from_dict({**DONE, "output": {"video_url": "https://cdn.test/o.mp4"}})

    def handler(r: httpx.Request, i: int) -> httpx.Response:
        return httpx.Response(200, content=b"new bytes")

    real, link = tmp_path / "real", tmp_path / "link"
    real.write_bytes(b"an older, longer content")
    real.chmod(0o600)
    link.symlink_to(real)
    assert call(lambda c: c.tasks.download_to(task, link), handler) == 9
    assert link.is_symlink() and real.read_bytes() == b"new bytes" and stat.S_IMODE(real.stat().st_mode) == 0o600
    assert call(lambda c: c.tasks.download(task), handler).write_to(tmp_path / "fresh") == 9
    assert call(lambda c: c.tasks.download_to(task, os.devnull), handler) == 9
    assert sorted(os.listdir(tmp_path)) == ["fresh", "link", "real"]


@pytest.mark.skipif(os.name == "nt" or getattr(os, "geteuid", lambda: 0)() == 0, reason="needs POSIX permissions that bind")
def test_a_locked_directory_gets_a_writable_file_written_in_place(call, tmp_path: Path) -> None:
    task = vber.Task.from_dict({**DONE, "output": {"video_url": "https://cdn.test/o.mp4"}})

    def handler(r: httpx.Request, i: int) -> httpx.Response:
        return httpx.Response(200, content=b"new bytes")

    locked = tmp_path / "locked"
    locked.mkdir()
    (locked / "v.mp4").write_bytes(b"an older, longer content")
    locked.chmod(0o555)
    try:
        assert call(lambda c: c.tasks.download_to(task, locked / "v.mp4"), handler) == 9
        assert (locked / "v.mp4").read_bytes() == b"new bytes"
        with pytest.raises(PermissionError):
            call(lambda c: c.tasks.download_to(task, locked / "fresh.mp4"), handler)
    finally:
        locked.chmod(0o755)
    assert os.listdir(locked) == ["v.mp4"]


def test_a_connection_error_names_only_the_host(call) -> None:
    signed = "https://cdn.test/o.mp4?X-Amz-Signature=s3cr3t&X-Amz-Credential=AKIDEXAMPLE"
    task = vber.Task.from_dict({**DONE, "output": {"video_url": signed}})

    def handler(r: httpx.Request, i: int) -> httpx.Response:
        raise httpx.ConnectError(f"Couldn't connect to server for \"{r.url}\".", request=r)

    for use in (lambda c: c.tasks.download(task), lambda c: c.account.retrieve()):
        with pytest.raises(vber.APIConnectionError) as e:
            call(use, handler)
        for secret in ("s3cr3t", "AKIDEXAMPLE", "?", "://"):
            assert secret not in str(e.value), str(e.value)
    assert vber._errors.reason_of(httpx.ConnectError(f"refused for {signed}")) == "refused"


def test_prefer_wait_outlasts_a_shorter_attempt_timeout(call) -> None:
    timeouts: List[float] = []

    def handler(r: httpx.Request, i: int) -> httpx.Response:
        timeouts.append(r.extensions["timeout"]["read"])
        return ok(DONE)

    call(lambda c: c.tasks.create(model="v", input={}, wait=30), handler, timeout=5)
    call(lambda c: c.tasks.create(model="v", input={}, wait=30, timeout=2), handler)
    call(lambda c: c.videos.create(model="v", prompt="x", wait=60), handler, timeout=5)
    call(run_task(max_wait=20), handler, timeout=5)
    assert timeouts == [45, 45, 75, 35]
