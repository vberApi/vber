"""Server-sent event streams (chat completions, Messages, Responses)."""

from __future__ import annotations

import codecs
import json
from dataclasses import dataclass
from typing import Any, AsyncIterator, Dict, Generic, Iterable, Iterator, List, Optional, Type, TypeVar

import httpx
from typing_extensions import Self

from ._errors import APIConnectionError, APITimeoutError, make_api_error, reason_of, unreadable
from ._models import ChatCompletion, ChatCompletionChunk, ChatUsage, ResponseMeta

__all__ = ["ServerSentEvent", "SSEDecoder", "Stream", "AsyncStream", "ChatCompletionStream", "AsyncChatCompletionStream"]

T = TypeVar("T")


@dataclass(frozen=True)
class ServerSentEvent:
    event: Optional[str]
    data: str
    id: Optional[str]


class SSEDecoder:
    """Incremental WHATWG event-stream parser: bytes in, events out (CRLF/LF/CR, multi-line data)."""

    def __init__(self) -> None:
        self._utf8 = codecs.getincrementaldecoder("utf-8")()
        self._buf = ""
        self._event: Optional[str] = None
        self._id: Optional[str] = None
        self._data: List[str] = []

    def feed(self, chunk: bytes) -> List[ServerSentEvent]:
        self._buf += self._utf8.decode(chunk)
        return self._lines(final=False)

    def close(self) -> List[ServerSentEvent]:
        self._buf += self._utf8.decode(b"", final=True)
        out = self._lines(final=True)
        if self._buf:
            self._field(self._buf)
            self._buf = ""
        ev = self._flush()
        return out + ([ev] if ev else [])

    def _lines(self, final: bool) -> List[ServerSentEvent]:
        out: List[ServerSentEvent] = []
        while True:
            idx = min((i for i in (self._buf.find("\r"), self._buf.find("\n")) if i >= 0), default=-1)
            if idx < 0:
                return out
            if self._buf[idx] == "\r" and idx == len(self._buf) - 1 and not final:
                return out  # may be the first half of CRLF
            line = self._buf[:idx]
            step = 2 if self._buf.startswith("\r\n", idx) else 1
            self._buf = self._buf[idx + step :]
            if line == "":
                ev = self._flush()
                if ev:
                    out.append(ev)
            else:
                self._field(line)

    def _field(self, line: str) -> None:
        if line.startswith(":"):
            return
        name, _, value = line.partition(":")
        if value.startswith(" "):
            value = value[1:]
        if name == "data":
            self._data.append(value)
        elif name == "event":
            self._event = value
        elif name == "id":
            self._id = value

    def _flush(self) -> Optional[ServerSentEvent]:
        if not self._data and self._event is None:
            return None
        ev = ServerSentEvent(self._event, "\n".join(self._data), self._id)
        self._event, self._data = None, []
        return ev


def _decode_event(sse: ServerSentEvent, cls: Optional[Type[Any]], meta: ResponseMeta) -> Any:
    try:
        payload = json.loads(sse.data)
    except ValueError:
        raise unreadable(f"malformed stream event: {sse.data[:200]}", meta.idempotency_key) from None
    is_error = sse.event == "error" or (
        isinstance(payload, dict)
        and payload.get("error") is not None
        and payload.get("type") in (None, "error")
        and "object" not in payload
    )
    if is_error:
        err = make_api_error(None, payload, meta.headers)
        err.idempotency_key = meta.idempotency_key
        raise err
    if cls is not None and isinstance(payload, dict):
        return cls.from_dict(payload)
    return payload


def connection_lost(e: httpx.TransportError, key: Optional[str]) -> APIConnectionError:
    """The SDK error of a body that stopped, or stalled past the timeout, before its end."""
    if isinstance(e, httpx.TimeoutException):
        err: APIConnectionError = APITimeoutError(f"the response stalled for longer than the timeout ({reason_of(e)})")
    else:
        err = APIConnectionError(f"the connection was lost while reading the response: {reason_of(e)}")
    err.idempotency_key = key
    return err


class Stream(Generic[T]):
    """A streamed response: iterate it (once). Error events raise the matching typed ``APIError``; a
    connection lost mid-way raises ``APIConnectionError`` and is not retried."""

    def __init__(self, response: httpx.Response, cls: Optional[Type[Any]], meta: ResponseMeta) -> None:
        self.response = response
        self.meta = meta
        self._cls = cls
        self._consumed = False

    def _items(self) -> Iterator[Any]:
        decoder = SSEDecoder()
        try:
            for chunk in self.response.iter_bytes():
                for sse in decoder.feed(chunk):
                    if sse.data == "[DONE]":
                        return
                    if sse.data:
                        yield _decode_event(sse, self._cls, self.meta)
            for sse in decoder.close():
                if sse.data and sse.data != "[DONE]":
                    yield _decode_event(sse, self._cls, self.meta)
        except httpx.TransportError as e:
            raise connection_lost(e, self.meta.idempotency_key) from e
        finally:
            self.response.close()

    def __iter__(self) -> Iterator[T]:
        if self._consumed:
            raise RuntimeError("a Stream can be iterated only once")
        self._consumed = True
        return self._items()

    def close(self) -> None:
        """Stops reading and closes the connection (the request is canceled server-side)."""
        self.response.close()

    def __enter__(self) -> Self:
        return self

    def __exit__(self, *exc: object) -> None:
        self.close()


class AsyncStream(Generic[T]):
    """The asyncio counterpart of :class:`Stream`: ``async for`` over it."""

    def __init__(self, response: httpx.Response, cls: Optional[Type[Any]], meta: ResponseMeta) -> None:
        self.response = response
        self.meta = meta
        self._cls = cls
        self._consumed = False

    async def _items(self) -> AsyncIterator[Any]:
        decoder = SSEDecoder()
        try:
            async for chunk in self.response.aiter_bytes():
                for sse in decoder.feed(chunk):
                    if sse.data == "[DONE]":
                        return
                    if sse.data:
                        yield _decode_event(sse, self._cls, self.meta)
            for sse in decoder.close():
                if sse.data and sse.data != "[DONE]":
                    yield _decode_event(sse, self._cls, self.meta)
        except httpx.TransportError as e:
            raise connection_lost(e, self.meta.idempotency_key) from e
        finally:
            await self.response.aclose()

    def __aiter__(self) -> AsyncIterator[T]:
        if self._consumed:
            raise RuntimeError("a Stream can be iterated only once")
        self._consumed = True
        return self._items()

    async def close(self) -> None:
        """Stops reading and closes the connection (the request is canceled server-side)."""
        await self.response.aclose()

    async def __aenter__(self) -> Self:
        return self

    async def __aexit__(self, *exc: object) -> None:
        await self.close()


class _ChatAccumulator:
    def __init__(self) -> None:
        self.head: Optional[ChatCompletionChunk] = None
        self.usage: Optional[ChatUsage] = None
        self.choices: Dict[int, Dict[str, Any]] = {}

    def add(self, chunk: ChatCompletionChunk) -> None:
        if self.head is None:
            self.head = chunk
        if chunk.usage is not None:
            self.usage = chunk.usage
        for c in chunk.choices:
            acc = self.choices.setdefault(c.index, {"content": "", "reasoning": "", "refusal": "", "finish": None, "tools": {}})
            d = c.delta
            acc["content"] += d.content or ""
            acc["reasoning"] += d.reasoning_content or ""
            acc["refusal"] += d.refusal or ""
            if c.finish_reason:
                acc["finish"] = c.finish_reason
            for t in d.tool_calls or []:
                prev = acc["tools"].setdefault(t.index, {"id": "", "type": "function", "function": {"name": "", "arguments": ""}})
                if t.id:
                    prev["id"] = t.id
                if t.function:
                    prev["function"]["name"] += t.function.name or ""
                    prev["function"]["arguments"] += t.function.arguments or ""

    def result(self, meta: ResponseMeta) -> ChatCompletion:
        if self.head is None or self.usage is None:
            raise unreadable("the stream ended before its final usage chunk", meta.idempotency_key)
        choices = []
        for index in sorted(self.choices):
            a = self.choices[index]
            msg: Dict[str, Any] = {"role": "assistant", "content": a["content"] or (None if a["tools"] else "")}
            if a["reasoning"]:
                msg["reasoning_content"] = a["reasoning"]
            if a["refusal"]:
                msg["refusal"] = a["refusal"]
            if a["tools"]:
                msg["tool_calls"] = [a["tools"][i] for i in sorted(a["tools"])]
            choices.append({"index": index, "message": msg, "finish_reason": a["finish"] or "stop"})
        return ChatCompletion.from_dict(
            {
                "id": self.head.id,
                "object": "chat.completion",
                "created": self.head.created,
                "model": self.head.model,
                "choices": choices,
                "usage": self.usage.to_dict(),
            }
        )


class ChatCompletionStream(Stream[ChatCompletionChunk]):
    """A chat completion stream; ``usage`` (tokens and ``cost``) is set once it has ended."""

    usage: Optional[ChatUsage] = None

    def __iter__(self) -> Iterator[ChatCompletionChunk]:
        for chunk in super().__iter__():
            if chunk.usage is not None:
                self.usage = chunk.usage
            yield chunk

    def final_completion(self) -> ChatCompletion:
        """Reads the rest of the stream and joins it into one ``ChatCompletion``."""
        acc = _ChatAccumulator()
        for chunk in self:
            acc.add(chunk)
        return acc.result(self.meta)

    def text(self) -> Iterable[str]:
        """Yields only the text deltas of the first choice."""
        for chunk in self:
            if chunk.choices and chunk.choices[0].delta.content:
                yield chunk.choices[0].delta.content


class AsyncChatCompletionStream(AsyncStream[ChatCompletionChunk]):
    """The asyncio counterpart of :class:`ChatCompletionStream`; ``usage`` is set once it has ended."""

    usage: Optional[ChatUsage] = None

    async def _chunks(self) -> AsyncIterator[ChatCompletionChunk]:
        async for chunk in super().__aiter__():
            if chunk.usage is not None:
                self.usage = chunk.usage
            yield chunk

    def __aiter__(self) -> AsyncIterator[ChatCompletionChunk]:
        return self._chunks()

    async def final_completion(self) -> ChatCompletion:
        """Reads the rest of the stream and joins it into one ``ChatCompletion``."""
        acc = _ChatAccumulator()
        async for chunk in self:
            acc.add(chunk)
        return acc.result(self.meta)

    async def text(self) -> AsyncIterator[str]:
        """Yields only the text deltas of the first choice: ``async for t in stream.text()``."""
        async for chunk in self:
            if chunk.choices and chunk.choices[0].delta.content:
                yield chunk.choices[0].delta.content
