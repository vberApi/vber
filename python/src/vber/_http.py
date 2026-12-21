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
import time
import uuid
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Dict, Generator, List, Mapping, Optional, Tuple, Type, Union

import httpx

from ._errors import _BY_STATUS, APIConnectionError, APIError, APITimeoutError, VberError, make_api_error, parse_retry_after
from ._models import BaseModel, ConcurrencySlots, RateLimit, ResponseMeta
from ._streaming import AsyncStream, Stream
from ._version import __version__

RETRY_STATUS = frozenset({409, 429, 503})
"""Statuses retried automatically, with the same Idempotency-Key."""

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
    save_to: Optional[Union[str, "os.PathLike[str]"]] = None
    options: Dict[str, Any] = field(default_factory=dict)


@dataclass
class Sleep:
    seconds: float


Step = Union[Request, Sleep]
Op = Generator[Step, Any, Any]


class BinaryResponse:
    """Binary body (speech audio, a downloaded result) with its content type and meta."""

    def __init__(self, content: bytes, content_type: Optional[str], url: str, meta: ResponseMeta) -> None:
        self.content = content
        self.content_type = content_type
        self.url = url
        self.meta = meta

    def write_to(self, path: Union[str, "os.PathLike[str]"]) -> int:
        Path(path).write_bytes(self.content)
        return len(self.content)

    def __len__(self) -> int:
        return len(self.content)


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
            raise APIError(f"invalid JSON in the response: {resp.text[:200]}", status=resp.status_code, request_id=meta.request_id) from None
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
    return httpx.Timeout(cfg.timeout if t is None else t)


class SyncTransport:
    def __init__(self, cfg: Config, http_client: Optional[httpx.Client]) -> None:
        self.cfg = cfg
        self.http = http_client or httpx.Client(follow_redirects=False)
        self.owned = http_client is None

    def execute(self, req: Request) -> Any:
        url, headers, key = build(self.cfg, req)
        retries = req.options.get("max_retries")
        retries = self.cfg.max_retries if retries is None else retries
        for attempt in range(retries + 1):
            last = attempt >= retries
            try:
                hreq = self.http.build_request(req.method, url, headers=headers, timeout=_timeout(self.cfg, req), **_params(req), **body_of(req))
                stream = req.kind == "stream" or req.save_to is not None
                resp = self.http.send(hreq, stream=stream, follow_redirects=False)
                hops = 0
                while req.external and resp.is_redirect:
                    nxt = _next_hop(req, resp, hops)
                    resp.close()
                    if isinstance(nxt, VberError):
                        raise nxt
                    resp = self.http.send(nxt, stream=stream, follow_redirects=False)
                    hops += 1
            except httpx.TimeoutException as e:
                if not last:
                    time.sleep(backoff(attempt))
                    continue
                raise APITimeoutError(f"no response within the timeout ({e})") from e
            except httpx.TransportError as e:
                if not last:
                    time.sleep(backoff(attempt))
                    continue
                raise APIConnectionError(f"connection to {httpx.URL(url).host} failed: {e}") from e
            meta = meta_of(resp, key)
            if not _ok(req, resp):
                resp.read()
                resp.close()
                err = _error(self.cfg, req, resp)
                if not last and ((req.external and resp.status_code >= 500) or (not req.external and retryable(err))):
                    delay = backoff(attempt) if req.external else retry_delay(attempt, err, self.cfg.max_retry_delay)
                    if delay is not None:
                        time.sleep(delay)
                        continue
                raise err
            if req.kind == "stream":
                wrapper = req.stream_wrapper or Stream
                return wrapper(resp, req.stream_cls, meta)
            if req.save_to is not None:
                written = 0
                try:
                    with open(req.save_to, "wb") as fh:
                        for chunk in resp.iter_bytes():
                            fh.write(chunk)
                            written += len(chunk)
                finally:
                    resp.close()
                return written
            return decode(req, resp, meta)
        raise VberError("unreachable")  # pragma: no cover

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
        retries = req.options.get("max_retries")
        retries = self.cfg.max_retries if retries is None else retries
        for attempt in range(retries + 1):
            last = attempt >= retries
            try:
                hreq = self.http.build_request(req.method, url, headers=headers, timeout=_timeout(self.cfg, req), **_params(req), **body_of(req))
                stream = req.kind == "stream" or req.save_to is not None
                resp = await self.http.send(hreq, stream=stream, follow_redirects=False)
                hops = 0
                while req.external and resp.is_redirect:
                    nxt = _next_hop(req, resp, hops)
                    await resp.aclose()
                    if isinstance(nxt, VberError):
                        raise nxt
                    resp = await self.http.send(nxt, stream=stream, follow_redirects=False)
                    hops += 1
            except httpx.TimeoutException as e:
                if not last:
                    await asyncio.sleep(backoff(attempt))
                    continue
                raise APITimeoutError(f"no response within the timeout ({e})") from e
            except httpx.TransportError as e:
                if not last:
                    await asyncio.sleep(backoff(attempt))
                    continue
                raise APIConnectionError(f"connection to {httpx.URL(url).host} failed: {e}") from e
            meta = meta_of(resp, key)
            if not _ok(req, resp):
                await resp.aread()
                await resp.aclose()
                err = _error(self.cfg, req, resp)
                if not last and ((req.external and resp.status_code >= 500) or (not req.external and retryable(err))):
                    delay = backoff(attempt) if req.external else retry_delay(attempt, err, self.cfg.max_retry_delay)
                    if delay is not None:
                        await asyncio.sleep(delay)
                        continue
                raise err
            if req.kind == "stream":
                wrapper = req.stream_wrapper or AsyncStream
                return wrapper(resp, req.stream_cls, meta)
            if req.save_to is not None:
                written = 0
                try:
                    with open(req.save_to, "wb") as fh:
                        async for chunk in resp.aiter_bytes():
                            fh.write(chunk)
                            written += len(chunk)
                finally:
                    await resp.aclose()
                return written
            return decode(req, resp, meta)
        raise VberError("unreachable")  # pragma: no cover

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
