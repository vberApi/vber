from __future__ import annotations

import asyncio
import time

import httpx
import pytest

import vber
from conftest import KEY, fixture, respond

MSGS = [{"role": "user", "content": "hi"}]


def test_env_key_and_base_url(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("VBER_API_KEY", "sk-vb-from-env")
    monkeypatch.setenv("VBER_BASE_URL", "https://gw.example/v1/")
    c = vber.Vber()
    assert c.base_url == "https://gw.example"
    assert c._config.api_key == "sk-vb-from-env"


def test_missing_key_is_an_error_but_none_is_anonymous(monkeypatch: pytest.MonkeyPatch, make_client) -> None:
    monkeypatch.delenv("VBER_API_KEY", raising=False)
    with pytest.raises(vber.VberError, match="Missing API key"):
        vber.Vber()
    c, rec = make_client(lambda r, i: respond(fixture("models_list")), api_key=None)
    models = c.models.list(modality="video", locale="zh-TW")
    assert models.data and isinstance(models.data[0], vber.Model)
    assert "authorization" not in rec.calls[0].headers
    assert rec.calls[0].url.params["modality"] == "video"


def test_retiring_model(make_client) -> None:
    c, _ = make_client(lambda r, i: respond(fixture("model_deprecated" if i == 0 else "model_retrieve")))
    m = c.models.retrieve("seedance-1-0-pro-fast")
    assert (m.status, m.retires_at, m.replacement) == ("deprecated", 1799625600, "seedance-2-5")
    # Both are absent for a model that is not being retired.
    m = c.models.retrieve("seedance-1-0-pro-fast")
    assert m.retires_at is None and m.replacement is None


def test_invalid_base_url() -> None:
    with pytest.raises(vber.VberError, match="invalid base_url"):
        vber.Vber(api_key=KEY, base_url="ftp://x")


def test_headers_and_meta(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("account")), default_headers={"X-Trace": "abc"})
    acct = c.account.retrieve()
    h = rec.calls[0].headers
    assert h["authorization"] == f"Bearer {KEY}"
    assert h["user-agent"].startswith("vber-sdk-python/0.2.4")
    assert h["x-trace"] == "abc"
    assert "idempotency-key" not in h
    assert acct.meta is not None and acct.meta.request_id == fixture("account")["response"]["headers"]["X-Request-Id"]
    assert acct.meta.rate_limit is not None and acct.meta.rate_limit.limit == 3000
    assert isinstance(acct.concurrency, vber.Concurrency)
    pools = acct.concurrency.categories
    assert [p.category for p in pools] == ["text", "image", "video", "audio", "embedding"]
    assert all(isinstance(p, vber.ConcurrencyCategoryPool) and isinstance(p.queued, int) for p in pools)
    assert acct.concurrency.window_days == 28 and acct.concurrency.models == []
    m = vber.ConcurrencyModelPool.from_dict({"model": "x", "category": "video", "limit": 3, "in_use": 1, "queued": 0,
                                                "next_tier": {"min_spend": "500.0000", "concurrency": 6, "remaining": "1.0000"}, "downgrade_to": None})
    assert m.next_tier is not None and m.next_tier.concurrency == 6
    assert acct.to_dict()["object"] == "account"


def test_idempotency_key_auto_and_explicit(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("chat_completion")))
    r1 = c.chat.completions.create(model="dev-chat", messages=MSGS)
    k1 = rec.calls[0].headers["idempotency-key"]
    assert k1.startswith("sdk-") and len(k1) == 40
    assert r1.meta is not None and r1.meta.idempotency_key == k1 and r1.meta.cost == "0.0001"
    c.chat.completions.create(model="dev-chat", messages=MSGS, idempotency_key="order-42")
    assert rec.calls[1].headers["idempotency-key"] == "order-42"
    c.chat.completions.create(model="dev-chat", messages=MSGS)
    assert rec.calls[2].headers["idempotency-key"] != k1


def test_503_retried_with_same_key(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("error_503")) if i == 0 else respond(fixture("chat_completion")), max_retries=2)
    started = time.monotonic()
    out = c.chat.completions.create(model="dev-chat", messages=MSGS)
    assert len(rec.calls) == 2 and time.monotonic() - started >= 0.9
    assert rec.calls[0].headers["idempotency-key"] == rec.calls[1].headers["idempotency-key"]
    assert out.object == "chat.completion"


def test_long_retry_after_is_raised_at_once(make_client) -> None:
    fx = fixture("error_429")
    c, rec = make_client(lambda r, i: respond(fx, headers={**fx["response"]["headers"], "Retry-After": "120"}), max_retries=2)
    with pytest.raises(vber.RateLimitError) as ei:
        c.tasks.create(model="m", input={})
    assert ei.value.retry_after == 120 and ei.value.details == {"limit": 5, "in_use": 5, "category": "text", "model": None}
    assert len(rec.calls) == 1


def test_409_not_cancellable_is_not_retried_but_in_progress_is(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("error_409_not_cancellable")), max_retries=2)
    with pytest.raises(vber.TaskNotCancellableError) as ei:
        c.tasks.cancel("task_1")
    assert isinstance(ei.value, vber.ConflictError) and ei.value.status == 409 and len(rec.calls) == 1

    busy = {"status": 409, "headers": {"Retry-After": "0"}, "body": {"error": {"type": "conflict_error", "code": "request_in_progress", "message": "m", "request_id": "req_x"}}}
    c, rec = make_client(lambda r, i: respond(busy) if i == 0 else respond(fixture("task_create")), max_retries=2)
    assert c.tasks.create(model="m", input={}).object == "task"
    assert len(rec.calls) == 2 and rec.calls[0].headers["idempotency-key"] == rec.calls[1].headers["idempotency-key"]


def test_pool_limit_zero_is_not_retried_a_full_pool_is(make_client) -> None:
    fx = fixture("error_429")
    body = fx["response"]["body"]
    zero = {"error": {**body["error"], "details": {"limit": 0, "in_use": 0, "category": "video", "model": "m"}}}
    headers = {**fx["response"]["headers"], "Retry-After": "0"}
    c, rec = make_client(lambda r, i: respond(fx, headers=headers, body=zero), max_retries=2)
    with pytest.raises(vber.RateLimitError):
        c.tasks.create(model="m", input={})
    assert len(rec.calls) == 1
    c, rec = make_client(lambda r, i: respond(fx, headers=headers) if i == 0 else respond(fixture("chat_completion")), max_retries=2)
    c.chat.completions.create(model="dev-chat", messages=MSGS)
    assert len(rec.calls) == 2


def test_queue_full_names_the_pool(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("error_429_queue_full")), max_retries=2)
    with pytest.raises(vber.QueueFullError) as ei:
        c.tasks.create(model="seedance-1-0-pro-fast", input={})
    e = ei.value
    assert isinstance(e, vber.RateLimitError) and e.code == "queue_full" and e.retry_after == 90
    assert e.details == {"limit": 2, "in_use": 2, "category": "video", "model": "seedance-1-0-pro-fast", "queued": 100, "queue_limit": 100}
    assert len(rec.calls) == 1  # 90 s is above max_retry_delay


def test_concurrency_headers_on_meta(make_client) -> None:
    c, _ = make_client(lambda r, i: respond(fixture("chat_completion")))
    meta = c.chat.completions.create(model="dev-chat", messages=MSGS).meta
    assert meta is not None and meta.concurrency == vber.ConcurrencySlots(limit=50, remaining=49)
    c, _ = make_client(lambda r, i: respond(fixture("account")))
    acct = c.account.retrieve()
    assert acct.meta is not None and acct.meta.concurrency is None


def test_retries_exhausted(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("error_503"), headers={"Retry-After": "0"}), max_retries=2)
    with pytest.raises(vber.ServiceUnavailableError):
        c.account.retrieve()
    assert len(rec.calls) == 3


def test_400_not_retried(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("error_400")), max_retries=2)
    with pytest.raises(vber.BadRequestError) as ei:
        c.tasks.create(model="m", input={})
    assert ei.value.param == "duration" and len(rec.calls) == 1


def test_connection_errors_and_timeouts(make_client) -> None:
    def boom(r: httpx.Request, i: int) -> httpx.Response:
        raise httpx.ConnectError("refused")

    c, rec = make_client(boom, max_retries=1)
    with pytest.raises(vber.APIConnectionError):
        c.account.retrieve()
    assert len(rec.calls) == 2

    def slow(r: httpx.Request, i: int) -> httpx.Response:
        raise httpx.ReadTimeout("slow")

    c, rec = make_client(slow)
    with pytest.raises(vber.APITimeoutError):
        c.account.retrieve()


def test_per_call_timeout_and_extra_body(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("image_generation")))
    c.images.generate(model="seedream-4-0", prompt="fox", timeout=5, extra_body={"watermark": False}, extra_headers={"X-A": "1"})
    assert rec.json(0) == {"model": "seedream-4-0", "prompt": "fox", "watermark": False}
    assert rec.calls[0].extensions["timeout"]["read"] == 5
    assert rec.calls[0].headers["x-a"] == "1"


def test_context_manager_closes() -> None:
    with vber.Vber(api_key=KEY, base_url="http://api.test") as c:
        assert c.base_url == "http://api.test"


BUSY = {"status": 409, "headers": {}, "body": {"error": {"type": "conflict_error", "code": "request_in_progress", "message": "m", "request_id": "req_x"}}}


@pytest.fixture
def waits(monkeypatch: pytest.MonkeyPatch) -> list:
    """Retry waits pass at once and are recorded."""
    seen: list = []

    async def nap(seconds: float) -> None:
        seen.append(seconds)

    monkeypatch.setattr("vber._http.time.sleep", seen.append)
    monkeypatch.setattr("vber._http.asyncio.sleep", nap)
    return seen


def _lost_then_busy(r: httpx.Request, i: int) -> httpx.Response:
    if i == 0:
        raise httpx.ReadError("reset")
    return respond(BUSY if i < 20 else fixture("task_create"))


def test_running_request_is_waited_for_outside_the_retry_count(make_client, waits: list) -> None:
    # One retry, spent on the lost connection; the conflicts do not count.
    c, rec = make_client(_lost_then_busy, max_retries=1)
    assert c.tasks.create(model="m", input={}).object == "task"
    assert len(rec.calls) == 21 and len({r.headers["idempotency-key"] for r in rec.calls}) == 1


def test_running_request_is_waited_for_async(waits: list) -> None:
    keys: list = []

    def answer(r: httpx.Request) -> httpx.Response:
        keys.append(r.headers["idempotency-key"])
        return _lost_then_busy(r, len(keys) - 1)

    async def run() -> None:
        http = httpx.AsyncClient(transport=httpx.MockTransport(answer))
        c = vber.AsyncVber(api_key=KEY, base_url="http://api.test", http_client=http, max_retries=1)
        assert (await c.tasks.create(model="m", input={})).object == "task"
        await http.aclose()

    asyncio.run(run())
    assert len(keys) == 21 and len(set(keys)) == 1


def test_wait_for_a_running_request_ends_with_its_key(make_client, waits: list) -> None:
    c, rec = make_client(lambda r, i: respond(BUSY), max_retries=1)
    with pytest.raises(vber.ConflictError) as ei:
        c.tasks.create(model="m", input={})
    assert 590 < sum(waits) <= 600
    key = rec.calls[0].headers["idempotency-key"]
    assert ei.value.idempotency_key == key and key in str(ei.value)

    c, rec = make_client(lambda r, i: respond(BUSY), max_retries=0)
    with pytest.raises(vber.ConflictError):
        c.tasks.create(model="m", input={})
    assert len(rec.calls) == 1


def test_lost_post_names_its_key(make_client) -> None:
    def lose(r: httpx.Request, i: int) -> httpx.Response:
        raise httpx.ReadError("reset")

    c, rec = make_client(lose, max_retries=0)
    with pytest.raises(vber.APIConnectionError) as ei:
        c.tasks.create(model="m", input={})
    key = rec.calls[0].headers["idempotency-key"]
    assert ei.value.idempotency_key == key and key in str(ei.value)
    with pytest.raises(vber.APIConnectionError) as ei:
        c.account.retrieve()
    assert ei.value.idempotency_key is None


_CHUNK = b'data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"}}]}\n\n'
_FAILED = b'data: {"error":{"type":"api_error","code":"generation_failed","message":"m"}}\n\n'


class _Cut(httpx.SyncByteStream, httpx.AsyncByteStream):
    """One event, then the connection is lost."""

    def __iter__(self):  # type: ignore[no-untyped-def]
        yield _CHUNK
        raise httpx.ReadError("reset")

    async def __aiter__(self):  # type: ignore[no-untyped-def]
        yield _CHUNK
        raise httpx.ReadError("reset")


# Named in the message where the result is not known; an error event says how the request ended.
UNREAD = [
    (lambda: httpx.Response(200, content=_CHUNK + _FAILED), vber.GenerationFailedError, False),
    (lambda: httpx.Response(200, content=_CHUNK + b"data: oops\n\n"), vber.APIError, True),
    (lambda: httpx.Response(200, content=_CHUNK), vber.APIError, True),
    (lambda: httpx.Response(200, stream=_Cut()), vber.APIConnectionError, True),
]


@pytest.mark.parametrize("answer, cls, named", UNREAD)
def test_a_stream_that_fails_carries_its_key(make_client, answer, cls, named) -> None:
    c, rec = make_client(lambda r, i: answer())
    with pytest.raises(cls) as ei:
        c.chat.completions.stream(model="m", messages=[]).final_completion()
    key = rec.calls[0].headers["idempotency-key"]
    assert ei.value.idempotency_key == key and (key in str(ei.value)) is named

    async def run() -> None:
        http = httpx.AsyncClient(transport=httpx.MockTransport(lambda r: answer()))
        ac = vber.AsyncVber(api_key=KEY, base_url="http://api.test", http_client=http)
        stream = await ac.chat.completions.stream(model="m", messages=[], idempotency_key="order-42")
        with pytest.raises(cls) as ei:
            await stream.final_completion()
        assert ei.value.idempotency_key == "order-42" and ("order-42" in str(ei.value)) is named
        await http.aclose()

    asyncio.run(run())


def test_an_unreadable_answer_names_its_key(make_client) -> None:
    c, rec = make_client(lambda r, i: httpx.Response(200, text="<html>"))
    with pytest.raises(vber.APIError) as ei:
        c.tasks.create(model="m", input={})
    key = rec.calls[0].headers["idempotency-key"]
    assert ei.value.idempotency_key == key and key in str(ei.value)
