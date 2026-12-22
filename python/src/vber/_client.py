"""The ``Vber`` (sync) and ``AsyncVber`` (asyncio) clients."""

from __future__ import annotations

import os
from typing import Any, Dict, Optional, Sequence, Union
from urllib.parse import urlparse

import httpx

from . import _resources as r
from ._errors import VberError
from ._http import AsyncTransport, Config, SyncTransport
from ._webhooks import Webhooks

DEFAULT_BASE_URL = "https://api.vber.ai"
DEFAULT_TIMEOUT = 600.0
DEFAULT_MAX_RETRIES = 2
DEFAULT_MAX_RETRY_DELAY = 60.0

_MISSING: Any = object()


def _config(
    api_key: Optional[str],
    base_url: Optional[str],
    timeout: float,
    max_retries: int,
    max_retry_delay: float,
    default_headers: Optional[Dict[str, str]],
) -> Config:
    if api_key is _MISSING:
        api_key = os.environ.get("VBER_API_KEY") or None
        if api_key is None:
            raise VberError("Missing API key: pass api_key= or set VBER_API_KEY (api_key=None for anonymous catalogue calls).")
    url = (base_url or os.environ.get("VBER_BASE_URL") or DEFAULT_BASE_URL).strip().rstrip("/")
    if url.endswith("/v1"):
        url = url[:-3]
    if urlparse(url).scheme not in ("http", "https") or not urlparse(url).netloc:
        raise VberError(f"invalid base_url: {base_url}")
    return Config(
        api_key=api_key.strip() if api_key else None,
        base_url=url,
        timeout=timeout,
        max_retries=max_retries,
        max_retry_delay=max_retry_delay,
        default_headers=dict(default_headers or {}),
    )


class Vber:
    """The vber.ai API client.

    ``api_key`` defaults to ``VBER_API_KEY`` (pass ``None`` explicitly for anonymous catalogue
    calls); ``base_url`` to ``VBER_BASE_URL``, then the production API. Connection errors,
    timeouts, 429 and 503 are retried ``max_retries`` times, honouring ``Retry-After`` up to
    ``max_retry_delay`` seconds; every POST carries an Idempotency-Key, reused by its retries. A
    request answered 409 ``request_in_progress`` is repeated for up to 10 minutes without counting
    (``max_retries=0`` turns that off too).
    """

    def __init__(
        self,
        *,
        api_key: Optional[str] = _MISSING,
        base_url: Optional[str] = None,
        timeout: float = DEFAULT_TIMEOUT,
        max_retries: int = DEFAULT_MAX_RETRIES,
        max_retry_delay: float = DEFAULT_MAX_RETRY_DELAY,
        default_headers: Optional[Dict[str, str]] = None,
        webhook_secret: Union[str, Sequence[str], None] = None,
        http_client: Optional[httpx.Client] = None,
    ) -> None:
        self._config = _config(api_key, base_url, timeout, max_retries, max_retry_delay, default_headers)
        self._transport = SyncTransport(self._config, http_client)
        self.models = r.Models(self)
        self.chat = r.Chat(self)
        self.embeddings = r.Embeddings(self)
        self.images = r.Images(self)
        self.audio = r.Audio(self)
        self.tasks = r.Tasks(self)
        self.videos = r.Videos(self)
        self.files = r.Files(self)
        self.account = r.AccountResource(self)
        self.messages = r.Messages(self)
        self.responses = r.Responses(self)
        self.webhooks = Webhooks(webhook_secret if webhook_secret is not None else os.environ.get("VBER_WEBHOOK_SECRET"))

    @property
    def base_url(self) -> str:
        return self._config.base_url

    def close(self) -> None:
        self._transport.close()

    def __enter__(self) -> "Vber":
        return self

    def __exit__(self, *exc: object) -> None:
        self.close()


class AsyncVber:
    """The asyncio client; same surface as :class:`Vber`, every method awaitable."""

    def __init__(
        self,
        *,
        api_key: Optional[str] = _MISSING,
        base_url: Optional[str] = None,
        timeout: float = DEFAULT_TIMEOUT,
        max_retries: int = DEFAULT_MAX_RETRIES,
        max_retry_delay: float = DEFAULT_MAX_RETRY_DELAY,
        default_headers: Optional[Dict[str, str]] = None,
        webhook_secret: Union[str, Sequence[str], None] = None,
        http_client: Optional[httpx.AsyncClient] = None,
    ) -> None:
        self._config = _config(api_key, base_url, timeout, max_retries, max_retry_delay, default_headers)
        self._transport = AsyncTransport(self._config, http_client)
        self.models = r.AsyncModels(self)
        self.chat = r.AsyncChat(self)
        self.embeddings = r.AsyncEmbeddings(self)
        self.images = r.AsyncImages(self)
        self.audio = r.AsyncAudio(self)
        self.tasks = r.AsyncTasks(self)
        self.videos = r.AsyncVideos(self)
        self.files = r.AsyncFiles(self)
        self.account = r.AsyncAccountResource(self)
        self.messages = r.AsyncMessages(self)
        self.responses = r.AsyncResponses(self)
        self.webhooks = Webhooks(webhook_secret if webhook_secret is not None else os.environ.get("VBER_WEBHOOK_SECRET"))

    @property
    def base_url(self) -> str:
        return self._config.base_url

    async def close(self) -> None:
        await self._transport.close()

    async def __aenter__(self) -> "AsyncVber":
        return self

    async def __aexit__(self, *exc: object) -> None:
        await self.close()
