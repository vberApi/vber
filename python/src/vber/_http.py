"""HTTP core: request descriptions, retries, response decoding — one sync and one async executor.

Multi-step operations (``tasks.wait``, ``tasks.run``, ``files.upload``) are written once as
generators that yield :class:`Request` / :class:`Sleep` steps; :func:`drive` and
:func:`adrive` run them on the sync or the async client.
"""

from __future__ import annotations

import asyncio
import os
import platform
import random
import stat
import time
import uuid
from contextlib import contextmanager, suppress
from dataclasses import dataclass, field
from typing import Any, BinaryIO, Callable, Dict, Generator, Iterator, List, Mapping, Optional, Tuple, Type, Union

import httpx

from ._errors import _BY_STATUS, APIConnectionError, APIError, APITimeoutError, VberError, make_api_error, parse_retry_after, reason_of, unreadable
from ._models import BaseModel, ConcurrencySlots, RateLimit, ResponseMeta
from ._streaming import AsyncStream, Stream, connection_lost
from ._version import __version__

RETRY_STATUS = frozenset({409, 429, 503})
"""Statuses retried automatically, with the same Idempotency-Key."""

IN_PROGRESS_WAIT = 600.0
"""Seconds one call goes on repeating a request answered ``request_in_progress``: the API's own limit on
a synchronous call, after which the first attempt has ended either way."""

FileTuple = Tuple[str, bytes, Optional[str]]


@dataclass
class Config:
    api_key: Optional[str]
    base_url: str
    timeout: float
    max_retries: int
    max_retry_delay: float
    default_headers: Dict[str, str]


@dataclass
class Request:
    method: str
    path: str
    """API path (``/v1/...``), or an absolute URL when ``external`` is true."""
    query: Optional[Mapping[str, Any]] = None
    json: Any = None
    data: Optional[Dict[str, str]] = None
    files: Optional[List[Tuple[str, FileTuple]]] = None
    content: Optional[bytes] = None
    headers: Optional[Dict[str, str]] = None
    cast: Optional[Type[Any]] = None
    kind: str = "json"
    """``json`` | ``stream`` | ``binary`` | ``text`` | ``redirect`` | ``none``."""
    stream_cls: Optional[Type[Any]] = None
    stream_wrapper: Optional[Type[Any]] = None
    external: bool = False
    """A CDN or pre-signed storage URL: no API key, no default headers, no Idempotency-Key."""
    anonymous: bool = False
    save_to: Union[None, str, "os.PathLike[str]", Callable[[Optional[str]], str]] = None
    """Where the body goes; a function is asked once the content type is known."""
    options: Dict[str, Any] = field(default_factory=dict)
    deadline: Optional[float] = None
    """Poll of a wait: no attempt starts, or waits longer than ``MIN_ATTEMPT``, past this ``time.monotonic()``."""


MIN_ATTEMPT = 10.0
"""Timeout an attempt keeps even when the deadline is nearer, in seconds."""


@dataclass
class Sleep:
    seconds: float


Step = Union[Request, Sleep]
Op = Generator[Step, Any, Any]


@contextmanager
def replacing(path: Union[str, "os.PathLike[str]"]) -> Iterator[BinaryIO]:
    """Opens a temporary file beside ``path`` that takes its place once everything is written: a
    failure leaves no partial file, and an existing one as it was. A writable file in a directory
    where no file can be created is written in place instead."""
    exists = os.path.exists(path)
    if exists and not os.path.isfile(path):
        with open(path, "wb") as device:  # /dev/stdout, a pipe: there is nothing to replace
            yield device
        return
    target = os.path.realpath(path)  # write through a link
    part = os.path.join(os.path.dirname(target), f".vber-{uuid.uuid4().hex}.part")
    try:
        fh = open(part, "xb")
    except PermissionError:
        if not exists:
            raise
        # A directory that lets nobody create a file in it, holding a file that can be written:
        # write that file in place (a transfer cut off then leaves it partial).
        with open(target, "wb") as direct:
            yield direct
        return
    try:
        with fh:
            yield fh
        if exists:
            os.chmod(part, stat.S_IMODE(os.stat(target).st_mode))
        os.replace(part, target)
    except BaseException:
        with suppress(OSError):
            os.unlink(part)
        raise


class BinaryResponse:
    """Binary body (speech audio, a downloaded result) with its content type and meta."""

    def __init__(self, content: bytes, content_type: Optional[str], url: str, meta: ResponseMeta) -> None:
        self.content = content
        self.content_type = content_type
        self.url = url
        self.meta = meta

    def write_to(self, path: Union[str, "os.PathLike[str]"]) -> int:
        with replacing(path) as fh:
            fh.write(self.content)
        return len(self.content)

    def __len__(self) -> int:
        return len(self.content)


def target_of(req: Request, resp: httpx.Response) -> Union[str, "os.PathLike[str]"]:
    assert req.save_to is not None
    return req.save_to(resp.headers.get("content-type")) if callable(req.save_to) else req.save_to


def user_agent() -> str:
    return f"vber-sdk-python/{__version__} (python/{platform.python_version()}; httpx/{httpx.__version__})"


def _query(q: Optional[Mapping[str, Any]]) -> Dict[str, Any]:
    out: Dict[str, Any] = {}
    for k, v in (q or {}).items():
        if v is None:
            continue
        out[k] = ("true" if v else "false") if isinstance(v, bool) else v
    return out


def _params(req: Request) -> Dict[str, Any]:
    # Never pass `params` for a URL that already has a query: httpx would re-encode a pre-signed
    # URL's query string and break its signature.
    q = _query(req.query)
    return {"params": q} if q else {}


def build(cfg: Config, req: Request) -> Tuple[str, Dict[str, str], Optional[str]]:
    """URL, headers and Idempotency-Key of a request."""
    if req.external:
        return req.path, {"user-agent": user_agent(), **{k.lower(): v for k, v in (req.headers or {}).items()}}, None
    headers: Dict[str, str] = {"accept": "application/json", "user-agent": user_agent()}
    headers.update({k.lower(): v for k, v in cfg.default_headers.items()})
    if cfg.api_key and not req.anonymous:
        headers["authorization"] = f"Bearer {cfg.api_key}"
    key = None
    if req.method == "POST":
        key = req.options.get("idempotency_key") or f"sdk-{uuid.uuid4()}"
        headers["idempotency-key"] = key
    headers.update({k.lower(): v for k, v in (req.headers or {}).items()})
    headers.update({k.lower(): v for k, v in (req.options.get("extra_headers") or {}).items()})
    return cfg.base_url + req.path, headers, key


def body_of(req: Request) -> Dict[str, Any]:
    kw: Dict[str, Any] = {}
    if req.files is not None:
        kw["files"] = req.files
        kw["data"] = req.data or {}
    elif req.content is not None:
        kw["content"] = req.content
    elif req.json is not None:
        body = req.json
        extra = req.options.get("extra_body")
        if extra and isinstance(body, dict):
            body = {**body, **extra}
        kw["json"] = body
    return kw


def meta_of(resp: httpx.Response, key: Optional[str]) -> ResponseMeta:
    h = resp.headers

    def num(name: str) -> Optional[int]:
        v = h.get(name)
        try:
            return int(v) if v is not None else None
        except ValueError:
            return None

    limit = num("x-ratelimit-limit")
    pool = num("x-concurrency-limit")
    return ResponseMeta(
        status=resp.status_code,
        request_id=h.get("x-request-id"),
        cost=h.get("x-cost"),
        rate_limit=RateLimit(limit, num("x-ratelimit-remaining") or 0, num("x-ratelimit-reset") or 0) if limit is not None else None,
        idempotency_key=key,
        headers={k.lower(): v for k, v in h.items()},
        concurrency=ConcurrencySlots(pool, num("x-concurrency-remaining") or 0) if pool is not None else None,
    )


def error_of(resp: httpx.Response) -> APIError:
    text = resp.text if resp.content is not None else ""
    body: Any = text
    try:
        body = resp.json() if text else None
    except ValueError:
        pass
    return make_api_error(resp.status_code, body, {k.lower(): v for k, v in resp.headers.items()})


def download_error(resp: httpx.Response, host: str, upload: bool = False) -> APIError:
    """The error of a failed download from (or upload to) a CDN or storage host: class by status,
    and only the status and host in the message. The body (storage XML naming a bucket and key) is
    dropped."""
    headers = {k.lower(): v for k, v in resp.headers.items()}
    if upload:
        message = f"could not upload the file: HTTP {resp.status_code} to {host}"
    else:
        message = f"could not download the file: HTTP {resp.status_code} from {host}"
    err = _BY_STATUS.get(resp.status_code, APIError)(
        message, status=resp.status_code, retry_after=parse_retry_after(headers.get("retry-after")), headers=headers
    )
    err.args = (message,)
    return err


_DEFAULT_PORTS = {"http": 80, "https": 443}


def _origin(url: httpx.URL) -> Tuple[str, str, Optional[int]]:
    scheme = url.scheme.lower()
    return scheme, url.host.lower(), url.port or _DEFAULT_PORTS.get(scheme)


def shown_host(url: httpx.URL) -> str:
    """The host named in a transfer error, the same in every SDK: the lowercased host name, plus
    ``:port`` only when the port is not the scheme's default."""
    host = url.host.lower()
    if ":" in host:
        host = f"[{host}]"
    port = url.port
    if port is not None and port != _DEFAULT_PORTS.get(url.scheme.lower()):
        host += f":{port}"
    return host


MAX_REDIRECTS = 5
"""The most redirects a transfer to or from a CDN or storage host follows."""


def _next_hop(req: Request, resp: httpx.Response, hops: int) -> Union[httpx.Request, VberError]:
    """The request a redirect of a transfer leads to, or the error refusing it: past
    ``MAX_REDIRECTS`` or from https to http. The error names the host only, never the signed URL."""
    what = "downloading the file from" if req.method == "GET" else "uploading the file to"
    here = resp.request.url
    nxt = resp.next_request
    if nxt is None or hops >= MAX_REDIRECTS:
        return VberError(f"too many redirects {what} {shown_host(here)}")
    if here.scheme.lower() == "https" and nxt.url.scheme.lower() == "http":
        return VberError(f"refusing a redirect from https to http {what} {shown_host(here)}")
    return nxt


def _error(cfg: Config, req: Request, resp: httpx.Response) -> APIError:
    # The origin that answered, after any redirect: storage can share the API's host name on
    # another port (a local stack), so the port counts too.
    if req.external and _origin(resp.url) != _origin(httpx.URL(cfg.base_url)):
        return download_error(resp, shown_host(resp.url), upload=req.method != "GET")
    return error_of(resp)


def backoff(attempt: int) -> float:
    return min(0.5 * 2**attempt, 8.0) * (1 - random.random() * 0.25)


def retryable(err: APIError) -> bool:
    """A retried status, except a 409 that is not ``request_in_progress`` (a task that can no longer
    be canceled stays so) and a 429 ``concurrency_limit_exceeded`` whose limit is 0 (the model is not
    available to the account, or the API key's own limit is 0; waiting does not change that)."""
    if err.status not in RETRY_STATUS:
        return False
    if err.status == 409:
        return err.code in (None, "request_in_progress")
    if err.code == "concurrency_limit_exceeded" and (err.details or {}).get("limit") == 0:
        return False
    return True


def in_progress(err: APIError) -> bool:
    """The first request under the same Idempotency-Key is still running."""
    return err.status == 409 and err.code == "request_in_progress"


def transient(err: VberError) -> bool:
    """Whether polling a task goes on after this error: a lost connection, a timeout, 408, 429
    (unless its limit is 0) or any 5xx says nothing about the task."""
    if isinstance(err, APIConnectionError):
        return True
    if not isinstance(err, APIError) or err.status is None:
        return False
    return err.status == 408 or err.status >= 500 or (err.status == 429 and retryable(err))


def retry_delay(attempt: int, err: APIError, cap: float) -> Optional[float]:
    if err.retry_after is not None:
        return None if err.retry_after > cap else err.retry_after
    return backoff(attempt)


def attach(obj: Any, meta: ResponseMeta) -> Any:
    if isinstance(obj, BaseModel):
        object.__setattr__(obj, "_meta", meta)
    return obj


def decode(req: Request, resp: httpx.Response, meta: ResponseMeta) -> Any:
    if req.kind == "json":
        try:
            data = resp.json() if resp.content else {}
        except ValueError:
            raise unreadable(
                f"invalid JSON in the response: {resp.text[:200]}", meta.idempotency_key, status=resp.status_code, request_id=meta.request_id
            ) from None
        return attach(req.cast.from_dict(data), meta) if req.cast is not None else data
    if req.kind == "text":
        return resp.text
    if req.kind == "binary":
        return BinaryResponse(resp.content, resp.headers.get("content-type"), str(resp.url), meta)
    if req.kind == "redirect":
        return resp.headers.get("location"), resp.status_code
    return None


def _ok(req: Request, resp: httpx.Response) -> bool:
    return resp.is_success or (req.kind == "redirect" and 300 <= resp.status_code < 400)


def _timeout(cfg: Config, req: Request) -> httpx.Timeout:
    t = req.options.get("timeout")
    t = cfg.timeout if t is None else t
    if req.deadline is not None:
        left = max(MIN_ATTEMPT, req.deadline - time.monotonic())
        t = left if t is None else min(t, left)
    return httpx.Timeout(t)


def _streamed(req: Request) -> bool:
    """Whether the body is read after the attempt: a stream or a result download, never retried once begun."""
    return req.kind == "stream" or req.save_to is not None or (req.external and req.kind == "binary")


def _again(cfg: Config, req: Request, attempt: int, delay: float) -> bool:
    """Whether another attempt follows after ``delay``."""
    retries = req.options.get("max_retries")
    if attempt >= (cfg.max_retries if retries is None else retries):
        return False
    return req.deadline is None or time.monotonic() + delay < req.deadline


def _error_delay(cfg: Config, req: Request, attempt: int, err: APIError) -> Optional[float]:
    """How long to wait before retrying after an API error; ``None`` when it is not retried."""
    if req.external:
        return backoff(attempt) if err.status is not None and err.status >= 500 else None
    return retry_delay(attempt, err, cfg.max_retry_delay) if retryable(err) else None


class _Busy:
    """The wait of one call for its first attempt to finish (409 ``request_in_progress``). Giving up
    loses that attempt's result, and running the call again under a new key pays for it twice, so
    this wait is not part of the retry count."""

    def __init__(self) -> None:
        self.count = 0
        self.waited = 0.0

    def delay(self, cfg: Config, req: Request, key: Optional[str], err: APIError) -> Optional[float]:
        """Seconds until the request is repeated; ``None`` when this is not that case or the wait is over."""
        retries = req.options.get("max_retries")
        if not key or not in_progress(err) or (cfg.max_retries if retries is None else retries) <= 0:
            return None
        after = err.retry_after or backoff(self.count)
        if (err.retry_after or 0.0) > cfg.max_retry_delay or self.waited + after > IN_PROGRESS_WAIT:
            return None
        self.count += 1
        self.waited += after
        return after


def _keyed(err: VberError, key: Optional[str]) -> VberError:
    err.idempotency_key = key
    return err


class SyncTransport:
    def __init__(self, cfg: Config, http_client: Optional[httpx.Client]) -> None:
        self.cfg = cfg
        self.http = http_client or httpx.Client(follow_redirects=False)
        self.owned = http_client is None

    def execute(self, req: Request) -> Any:
        url, headers, key = build(self.cfg, req)
        stream = _streamed(req)
        attempt = 0
        busy = _Busy()
        while True:
            try:
                hreq = self.http.build_request(req.method, url, headers=headers, timeout=_timeout(self.cfg, req), **_params(req), **body_of(req))
                resp = self.http.send(hreq, stream=stream, follow_redirects=False)
                hops = 0
                while req.external and resp.is_redirect:
                    nxt = _next_hop(req, resp, hops)
                    resp.close()
                    if isinstance(nxt, VberError):
                        raise nxt
                    resp = self.http.send(nxt, stream=stream, follow_redirects=False)
                    hops += 1
                ok = _ok(req, resp)
                if not ok:
                    try:
                        resp.read()
                    finally:
                        resp.close()
            except httpx.TransportError as e:
                delay = backoff(attempt)
                if _again(self.cfg, req, attempt, delay):
                    time.sleep(delay)
                    attempt += 1
                    continue
                if isinstance(e, httpx.TimeoutException):
                    raise _keyed(APITimeoutError(f"no response within the timeout ({reason_of(e)})"), key) from e
                raise _keyed(APIConnectionError(f"connection to {httpx.URL(url).host} failed: {reason_of(e)}"), key) from e
            meta = meta_of(resp, key)
            if not ok:
                err = _error(self.cfg, req, resp)
                pause = busy.delay(self.cfg, req, key, err)
                if pause is not None:
                    time.sleep(pause)
                    continue
                wait = None if key and in_progress(err) else _error_delay(self.cfg, req, attempt, err)
                if wait is not None and _again(self.cfg, req, attempt, wait):
                    time.sleep(wait)
                    attempt += 1
                    continue
                raise _keyed(err, key)
            if req.kind == "stream":
                wrapper = req.stream_wrapper or Stream
                return wrapper(resp, req.stream_cls, meta)
            if stream:
                try:
                    if req.save_to is None:
                        resp.read()
                    else:
                        written = 0
                        with replacing(target_of(req, resp)) as fh:
                            for chunk in resp.iter_bytes():
                                fh.write(chunk)
                                written += len(chunk)
                        return written
                except httpx.TransportError as e:
                    raise connection_lost(e, key) from e
                finally:
                    resp.close()
            return decode(req, resp, meta)
    def close(self) -> None:
        if self.owned:
            self.http.close()


class AsyncTransport:
    def __init__(self, cfg: Config, http_client: Optional[httpx.AsyncClient]) -> None:
        self.cfg = cfg
        self.http = http_client or httpx.AsyncClient(follow_redirects=False)
        self.owned = http_client is None

    async def execute(self, req: Request) -> Any:
        url, headers, key = build(self.cfg, req)
        stream = _streamed(req)
        attempt = 0
        busy = _Busy()
        while True:
            try:
                hreq = self.http.build_request(req.method, url, headers=headers, timeout=_timeout(self.cfg, req), **_params(req), **body_of(req))
                resp = await self.http.send(hreq, stream=stream, follow_redirects=False)
                hops = 0
                while req.external and resp.is_redirect:
                    nxt = _next_hop(req, resp, hops)
                    await resp.aclose()
                    if isinstance(nxt, VberError):
                        raise nxt
                    resp = await self.http.send(nxt, stream=stream, follow_redirects=False)
                    hops += 1
                ok = _ok(req, resp)
                if not ok:
                    try:
                        await resp.aread()
                    finally:
                        await resp.aclose()
            except httpx.TransportError as e:
                delay = backoff(attempt)
                if _again(self.cfg, req, attempt, delay):
                    await asyncio.sleep(delay)
                    attempt += 1
                    continue
                if isinstance(e, httpx.TimeoutException):
                    raise _keyed(APITimeoutError(f"no response within the timeout ({reason_of(e)})"), key) from e
                raise _keyed(APIConnectionError(f"connection to {httpx.URL(url).host} failed: {reason_of(e)}"), key) from e
            meta = meta_of(resp, key)
            if not ok:
                err = _error(self.cfg, req, resp)
                pause = busy.delay(self.cfg, req, key, err)
                if pause is not None:
                    await asyncio.sleep(pause)
                    continue
                wait = None if key and in_progress(err) else _error_delay(self.cfg, req, attempt, err)
                if wait is not None and _again(self.cfg, req, attempt, wait):
                    await asyncio.sleep(wait)
                    attempt += 1
                    continue
                raise _keyed(err, key)
            if req.kind == "stream":
                wrapper = req.stream_wrapper or AsyncStream
                return wrapper(resp, req.stream_cls, meta)
            if stream:
                try:
                    if req.save_to is None:
                        await resp.aread()
                    else:
                        written = 0
                        with replacing(target_of(req, resp)) as fh:
                            async for chunk in resp.aiter_bytes():
                                fh.write(chunk)
                                written += len(chunk)
                        return written
                except httpx.TransportError as e:
                    raise connection_lost(e, key) from e
                finally:
                    await resp.aclose()
            return decode(req, resp, meta)
    async def close(self) -> None:
        if self.owned:
            await self.http.aclose()


def drive(transport: SyncTransport, op: Op) -> Any:
    """Runs a generator operation on the sync transport."""
    try:
        step = next(op)
        while True:
            try:
                if isinstance(step, Sleep):
                    time.sleep(step.seconds)
                    result: Any = None
                else:
                    result = transport.execute(step)
            except Exception as e:  # noqa: BLE001 - handed to the operation, which may handle it
                step = op.throw(e)
                continue
            step = op.send(result)
    except StopIteration as stop:
        return stop.value


async def adrive(transport: AsyncTransport, op: Op) -> Any:
    """Runs a generator operation on the async transport."""
    try:
        step = next(op)
        while True:
            try:
                if isinstance(step, Sleep):
                    await asyncio.sleep(step.seconds)
                    result: Any = None
                else:
                    result = await transport.execute(step)
            except Exception as e:  # noqa: BLE001
                step = op.throw(e)
                continue
            step = op.send(result)
    except StopIteration as stop:
        return stop.value
