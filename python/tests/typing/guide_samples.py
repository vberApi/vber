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
        if s.usage:
            assert_type(s.usage.cost, str)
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


def asset_library(client: vber.Vber) -> None:
    file = client.files.upload(b"x", content_type="image/png", purpose="library", folder="a/b", tags=["t"])
    assert_type(file.expires_at, Optional[int])
    assert_type(file.media, Optional[vber.FileMedia])
    assert_type(client.files.list(folder="", recursive=True), vber.SyncPage[vber.FileObject])
    assert_type(client.files.update(file.id, folder="", tags=[]), vber.FileObject)
    assert_type(client.files.delete(file.id), vber.FileDeleted)
    assert_type(client.files.usage().folders, List[vber.FileUsageFolder])
    assert_type(client.files.enable(), vber.FileUsage)
    assert_type(client.files.usage().enabled_at, Optional[int])
    assert_type(client.files.usage().min_paid, str)
    assert_type(client.files.download_content(file.id), vber.BinaryResponse)
