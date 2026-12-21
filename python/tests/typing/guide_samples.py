"""Type-checked only (``mypy --strict``, see ``[tool.mypy] files``), never run: the guide's patterns
must keep their precise types."""

from __future__ import annotations

from typing import Any, AsyncIterator, Dict, Iterable, List, Optional

from typing_extensions import assert_type

import vber

MESSAGES: List[Dict[str, Any]] = [{"role": "user", "content": "Hi"}]


def sync_stream(client: vber.Vber) -> None:
    with client.chat.completions.stream(model="m", messages=MESSAGES) as s:
        assert_type(s, vber.ChatCompletionStream)
        assert_type(s.text(), Iterable[str])
        assert_type(s.final_completion(), vber.ChatCompletion)
        assert_type(s.usage, Optional[vber.ChatUsage])
    with client.messages.stream(model="m", max_tokens=8, messages=MESSAGES) as m:
        assert_type(m, vber.Stream[vber.StreamEvent])


async def async_stream(client: vber.AsyncVber) -> None:
    async with await client.chat.completions.stream(model="m", messages=MESSAGES) as s:
        assert_type(s, vber.AsyncChatCompletionStream)
        assert_type(s.text(), AsyncIterator[str])
        async for t in s.text():
            assert_type(t, str)
        assert_type(await s.final_completion(), vber.ChatCompletion)
        assert_type(s.usage, Optional[vber.ChatUsage])


def queue_full(client: vber.Vber) -> None:
    try:
        client.tasks.create(model="m", input={"prompt": "x"})
    except vber.QueueFullError as e:
        assert_type(e.details, Dict[str, Any])
        print(f"{e.details['queued']} tasks already queued; retry in {e.retry_after}s or cancel some")
    except vber.APIError as e:
        assert_type(e.details, Optional[Dict[str, Any]])
