from __future__ import annotations

import asyncio
import json
from pathlib import Path

import httpx
import pytest

import vber
from conftest import KEY, Recorder, fixture, respond

MSGS = [{"role": "user", "content": "Write a one-line tagline about red foxes."}]


def test_chat_create_and_stream(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("chat_stream" if json.loads(r.content).get("stream") else "chat_completion")))
    out = c.chat.completions.create(model="dev-chat", messages=MSGS, temperature=0.2)
    assert rec.json(0) == {"model": "dev-chat", "messages": MSGS, "temperature": 0.2}
    assert out.usage.cost == out.meta.cost and isinstance(out.choices[0].message, vber.ChatCompletionMessage)

    stream = c.chat.completions.stream(model="dev-chat", messages=MSGS)
    assert isinstance(stream, vber.ChatCompletionStream)
    assert rec.json(1)["stream"] is True and rec.calls[1].headers["accept"] == "text/event-stream"
    text = "".join(ch.choices[0].delta.content or "" for ch in stream if ch.choices)
    assert text and stream.usage is not None and stream.usage.cost == "0.0001"

    final = c.chat.completions.stream(model="dev-chat", messages=MSGS).final_completion()
    assert final.choices[0].message.content == text and final.usage.total_tokens == stream.usage.total_tokens
    with pytest.raises(RuntimeError):
        list(stream)


def test_stream_error_event(make_client) -> None:
    sse = (
        'data: {"id":"req_1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"Hi"},"finish_reason":null}]}\n\n'
        'data: {"error":{"type":"api_error","code":"generation_failed","message":"Generation failed.","request_id":"req_1"}}\n\ndata: [DONE]\n\n'
    )
    c, _ = make_client(lambda r, i: httpx.Response(200, headers={"content-type": "text/event-stream"}, content=sse.encode()))
    seen = []
    with pytest.raises(vber.GenerationFailedError) as ei:
        for ch in c.chat.completions.stream(model="m", messages=MSGS):
            seen.append(ch)
    assert len(seen) == 1 and ei.value.status is None


def test_messages_and_responses(make_client) -> None:
    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.path == "/v1/messages":
            return respond(fixture("messages_stream" if json.loads(r.content).get("stream") else "messages_create"))
        return respond(fixture("responses_create"))

    c, _ = make_client(h)
    m = c.messages.create(model="dev-chat", max_tokens=64, messages=MSGS)
    assert m.type == "message" and m.text and m.usage.cost == m.meta.cost
    types = [ev.type for ev in c.messages.stream(model="dev-chat", max_tokens=64, messages=MSGS)]
    assert types[0] == "message_start" and types[-1] == "message_stop" and "message_delta" in types
    r = c.responses.create(model="dev-chat", input="hi")
    assert r.status == "completed" and r.output_text and r.usage is not None


def test_quotes_send_dry_run(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("chat_quote")))
    q = c.chat.completions.quote(model="dev-chat", messages=MSGS)
    assert isinstance(q, vber.Quote) and q.object == "quote"
    c.tasks.quote(model="v", input={"prompt": "x"})
    c.images.quote(model="i", prompt="x")
    c.embeddings.quote(model="e", input="x")
    c.audio.speech.quote(model="s", input="x", voice="v")
    c.videos.quote(model="v", prompt="x")
    c.messages.quote(model="dev-chat", max_tokens=8, messages=MSGS)
    c.responses.quote(model="dev-chat", input="x")
    assert all(rec.json(i)["dry_run"] is True for i in range(len(rec.calls)))
    assert [r.url.path for r in rec.calls] == ["/v1/chat/completions", "/v1/tasks", "/v1/images/generations", "/v1/embeddings", "/v1/audio/speech", "/v1/videos", "/v1/messages", "/v1/responses"]


def test_quote_states_charge_basis_and_max_cost(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("task_quote" if r.url.path == "/v1/tasks" else "chat_quote")))
    q = c.tasks.quote(model="v", input={"prompt": "x"}, max_cost="5.0000")
    assert rec.json(0)["max_cost"] == "5.0000" and rec.json(0)["dry_run"] is True
    assert q.charge_basis == "actual_usage" and q.max_cost == "5.0000"
    assert c.chat.completions.quote(model="dev-chat", messages=MSGS).max_cost is None


def test_max_cost_reaches_every_billable_call(make_client, tmp_path: Path) -> None:
    def handler(r: httpx.Request, i: int) -> httpx.Response:
        p = r.url.path
        stream = r.headers.get("accept") == "text/event-stream"
        names = {"/v1/audio/speech": "speech", "/v1/audio/transcriptions": "transcription", "/v1/embeddings": "embeddings",
                 "/v1/tasks": "task_create", "/v1/videos": "video_create", "/v1/responses": "responses_create",
                 "/v1/chat/completions": "chat_stream" if stream else "chat_completion",
                 "/v1/messages": "messages_stream" if stream else "messages_create"}
        return respond(fixture(names.get(p, "image_generation")))

    c, rec = make_client(handler)
    cap = "0.5000"
    c.chat.completions.create(model="dev-chat", messages=MSGS, max_cost=cap)
    c.chat.completions.stream(model="dev-chat", messages=MSGS, max_cost=cap).final_completion()
    c.embeddings.create(model="e", input="x", max_cost=cap)
    c.images.generate(model="i", prompt="x", max_cost=cap)
    c.images.edit(model="i", prompt="x", image="https://example.com/a.png", max_cost=cap)
    c.images.edit(model="i", prompt="x", image=b"\x01", max_cost=cap)
    c.audio.speech.create(model="s", input="x", voice="v", max_cost=cap)
    c.audio.transcriptions.create(file=b"\x01", model="t", max_cost=cap)
    c.tasks.create(model="v", input={"prompt": "x"}, max_cost=cap)
    c.videos.create(model="v", prompt="x", max_cost=cap)
    c.videos.create(model="v", prompt="x", input_reference=b"\x01", max_cost=cap)
    c.messages.create(model="dev-chat", max_tokens=8, messages=MSGS, max_cost=cap)
    c.responses.create(model="dev-chat", input="x", max_cost=cap)
    assert len(rec.calls) == 13
    for i, call in enumerate(rec.calls):
        if call.headers["content-type"].startswith("multipart/form-data"):
            assert b'name="max_cost"\r\n\r\n0.5000\r\n' in call.content, call.url.path
        else:
            assert rec.json(i)["max_cost"] == cap, call.url.path


def test_max_cost_exceeded_is_typed_and_not_retried(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("error_402_max_cost")), max_retries=2)
    with pytest.raises(vber.MaxCostExceededError) as ei:
        c.images.generate(model="i", prompt="x", max_cost="0.0001")
    e = ei.value
    assert isinstance(e, vber.BillingError)
    assert (e.status, e.code, e.param) == (402, "max_cost_exceeded", "max_cost")
    assert len(rec.calls) == 1


def test_embeddings_images_edit(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("embeddings" if r.url.path == "/v1/embeddings" else "image_generation")))
    e = c.embeddings.create(model="dev-embedding", input="A red fox")
    assert isinstance(e.data[0].embedding, list) and e.usage.cost == e.meta.cost
    img = c.images.generate(model="seedream-4-0", prompt="fox", size="1024x1024")
    assert img.data[0].url and img.cost == img.meta.cost
    c.images.edit(model="m", prompt="p", image="https://example.com/a.png")
    assert rec.json(2)["image"] == "https://example.com/a.png"
    c.images.edit(model="m", prompt="p", image=[b"\x01\x02", ("b.png", b"\x03", "image/png")], mask=b"\x04", n=2)
    body = rec.calls[3].content
    assert rec.calls[3].headers["content-type"].startswith("multipart/form-data")
    assert body.count(b'name="image"') == 2 and b'name="mask"' in body and b'name="n"\r\n\r\n2' in body


def test_speech_and_transcription(make_client, tmp_path: Path) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("speech" if r.url.path == "/v1/audio/speech" else "transcription")))
    audio = c.audio.speech.create(model="s", input="Hello", voice="v")
    assert audio.content_type == "audio/mpeg" and audio.meta.cost == "0.0012" and audio.content[:3] == b"ID3"
    assert audio.write_to(tmp_path / "a.mp3") == len(audio)
    f = tmp_path / "voice.wav"
    f.write_bytes(b"RIFF....")
    tr = c.audio.transcriptions.create(file=f, model="t", language="en")
    assert isinstance(tr, vber.TranscriptionResponse) and tr.text == "Red foxes hunt by sound."
    assert b'filename="voice.wav"' in rec.calls[1].content and b'name="language"' in rec.calls[1].content


def test_task_create_wait_list_cancel(make_client) -> None:
    first = fixture("task_list")

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.path == "/v1/tasks" and r.method == "POST":
            return respond(fixture("task_create_wait"))
        if r.url.path.endswith("/cancel"):
            return respond(fixture("task_cancel"))
        if "cursor" in r.url.params:
            return respond(first, body={**first["response"]["body"], "next_cursor": None, "data": first["response"]["body"]["data"][:1]})
        return respond(first)

    c, rec = make_client(h)
    t = c.tasks.create(model="seedance-1-0-pro-fast", input={"prompt": "x"}, wait=90)
    assert rec.calls[0].headers["prefer"] == "wait=60"
    assert rec.calls[0].extensions["timeout"]["read"] >= 75
    assert t.status == "succeeded" and t.is_terminal and t.meta.cost == t.cost
    page = c.tasks.list(limit=2, status="succeeded")
    assert len(page.data) == 2 and page.has_next_page()
    assert len(list(page)) == 3
    assert rec.calls[2].url.params["cursor"] == first["response"]["body"]["next_cursor"]
    assert rec.calls[2].url.params["status"] == "succeeded"
    assert c.tasks.cancel("task_1").object == "task"
    assert rec.calls[3].url.path == "/v1/tasks/task_1/cancel"


def test_wait_polls_and_run_raises(make_client) -> None:
    queued = fixture("task_create")["response"]["body"]
    done = fixture("task_succeeded")["response"]["body"]
    polls = {"n": 0}

    def h(r: httpx.Request, i: int) -> httpx.Response:
        polls["n"] += 1
        return httpx.Response(200, json=queued if polls["n"] < 3 else done)

    c, rec = make_client(h)
    t = c.tasks.wait(queued["id"], poll_interval=0.01)
    assert t.status == "succeeded" and polls["n"] == 3
    # The quote stays beside the charge once the task is terminal; no max_cost was set.
    # It is an estimate, not a cap, so the charge may differ from it.
    assert t.cost is not None and t.cost_estimate is not None and t.max_cost is None
    assert vber.Task.from_dict({**done, "max_cost": "0.5000"}).max_cost == "0.5000"

    failed = {**done, "status": "failed", "output": None, "cost": "0.0000", "error": {"type": "api_error", "code": "generation_failed", "message": "Generation failed."}}
    c, rec = make_client(lambda r, i: httpx.Response(200, json=failed))
    with pytest.raises(vber.TaskFailedError) as ei:
        c.tasks.run(model="v", input={})
    assert ei.value.code == "generation_failed" and ei.value.task.cost == "0.0000"
    assert rec.calls[0].headers["prefer"].startswith("wait=")

    waiting = fixture("task_queued")["response"]["body"]
    c, _ = make_client(lambda r, i: httpx.Response(200, json=waiting))
    with pytest.raises(vber.WaitTimeoutError) as wt:
        c.tasks.wait(vber.Task.from_dict(waiting), max_wait=0.05, poll_interval=0.02)
    assert wt.value.task.id == waiting["id"] and "still queued (position 1)" in str(wt.value)


def test_queued_task_and_on_update(make_client) -> None:
    queued = fixture("task_queued")["response"]["body"]
    done = fixture("task_succeeded")["response"]["body"]
    t = vber.Task.from_dict(queued)
    assert t.status == "queued" and t.queue_position == 1 and t.queued_at is not None and t.started_at is None
    assert t.is_cancellable and not t.is_terminal
    assert not vber.Task.from_dict(done).is_cancellable and vber.Task.from_dict(done).queue_position is None
    processing = {**queued, "status": "processing", "queue_position": None, "started_at": queued["created_at"] + 5}
    states = [{**queued, "queue_position": 3}, {**queued, "queue_position": 2}, queued, processing, done]
    c, _ = make_client(lambda r, i: httpx.Response(200, json=states[min(i, len(states) - 1)]))
    seen = []
    out = c.tasks.wait(queued["id"], poll_interval=0.005, max_poll_interval=0.005, on_update=lambda u: seen.append((u.status, u.queue_position)))
    assert out.status == "succeeded"
    assert seen == [("queued", 3), ("queued", 2), ("queued", 1), ("processing", None), ("succeeded", None)]

    # run(): a task that never left the queue fails with queue_timeout and is not charged.
    timed_out = {**queued, "status": "failed", "queue_position": None, "cost": "0.0000", "error": {
        "type": "rate_limit_error", "code": "queue_timeout",
        "message": "The task waited in the queue longer than the maximum queue time and was not started. Nothing was charged."}}
    c, _ = make_client(lambda r, i: httpx.Response(200, json=queued if i == 0 else timed_out))
    run_seen = []
    with pytest.raises(vber.TaskFailedError) as ei:
        c.tasks.run(model="v", input={}, poll_interval=0.005, on_update=lambda u: run_seen.append(u.status))
    assert ei.value.code == "queue_timeout" and ei.value.task.cost == "0.0000"
    assert run_seen == ["queued", "failed"]


def test_cancel_queued_is_free_started_is_not_cancellable(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("task_cancel")))
    t = c.tasks.cancel("task_123")
    assert rec.calls[0].method == "POST" and rec.calls[0].url.path == "/v1/tasks/task_123/cancel"
    assert t.status == "canceled" and t.cost == "0.0000" and t.started_at is None and t.queue_position is None
    c, rec = make_client(lambda r, i: respond(fixture("error_409_not_cancellable")))
    with pytest.raises(vber.TaskNotCancellableError) as ei:
        c.tasks.cancel("task_123")
    assert str(ei.value) == "409 task_not_cancellable: This task has already started or finished and can no longer be canceled."
    with pytest.raises(vber.TaskNotCancellableError):
        c.videos.delete("task_123")


def test_download_never_sends_the_key(make_client, tmp_path: Path) -> None:
    done = vber.Task.from_dict(fixture("task_succeeded")["response"]["body"])
    mp4 = b"\x00\x00\x00\x18ftypmp42"
    c, rec = make_client(lambda r, i: httpx.Response(200, headers={"content-type": "video/mp4"}, content=mp4), default_headers={"X-Secret": "s"})
    out = c.tasks.download(done)
    assert out.content[4:8] == b"ftyp"
    assert str(rec.calls[0].url) == done.output_urls()[0]
    assert "authorization" not in rec.calls[0].headers and "x-secret" not in rec.calls[0].headers
    assert c.tasks.download_to(done, tmp_path / "o.mp4") == len(mp4)
    assert (tmp_path / "o.mp4").read_bytes() == mp4
    failed = vber.Task.from_dict({**done.to_dict(), "status": "failed"})
    with pytest.raises(vber.VberError, match="only succeeded"):
        c.tasks.download(failed)


def test_output_urls_order() -> None:
    t = vber.Task.from_dict({**fixture("task_succeeded")["response"]["body"], "output": {"thumbnail_url": "https://c/t.jpg", "video_url": "https://c/v.mp4", "image_urls": ["https://c/1.png"], "seed": 7}})
    assert t.output_urls() == ["https://c/1.png", "https://c/v.mp4", "https://c/t.jpg"]


def test_video_download_follows_redirect_without_key(make_client) -> None:
    redirect = fixture("video_content")

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.path.endswith("/content"):
            return respond(redirect)
        return httpx.Response(200, headers={"content-type": "video/mp4"}, content=b"abc")

    c, rec = make_client(h)
    v = c.videos.download_content("task_1", variant="thumbnail")
    assert rec.calls[0].url.params["variant"] == "thumbnail" and rec.calls[0].headers["authorization"] == f"Bearer {KEY}"
    assert str(rec.calls[1].url) == redirect["response"]["headers"]["Location"] and "authorization" not in rec.calls[1].headers
    assert v.content == b"abc"


def test_videos_create_list_delete(make_client) -> None:
    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.method == "DELETE":
            return httpx.Response(200, json={"id": "task_1", "object": "video.deleted", "deleted": True})
        return respond(fixture("video_list" if r.method == "GET" else "video_create"))

    c, rec = make_client(h)
    v = c.videos.create(model="seedance-1-0-pro-fast", prompt="A fox", seconds="4", wait=10)
    assert isinstance(v, vber.Video) and rec.calls[0].headers["prefer"] == "wait=10"
    page = c.videos.list(limit=1)
    assert page.data[0].object == "video"
    assert c.videos.delete("task_1").deleted is True
    c.videos.create(model="m", prompt="p", input_reference=("ref.png", b"\x89PNG", "image/png"))
    assert b'name="input_reference"; filename="ref.png"' in rec.calls[-1].content


def test_files_upload(make_client) -> None:
    created = fixture("file_create")["response"]["body"]
    gets = {"n": 0}

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if str(r.url) == created["upload"]["url"]:
            return httpx.Response(200)
        if r.method == "POST":
            return respond(fixture("file_create"))
        gets["n"] += 1
        ready = gets["n"] >= 2
        return httpx.Response(200, json={**created, "upload": None, "status": "ready" if ready else "pending", "url": "http://api.test/v1/files/x" if ready else None})

    c, rec = make_client(h)
    f = c.files.upload(("fox.png", b"hello png"), content_type="image/png")
    assert f.status == "ready" and f.url
    reg = rec.json(0)
    assert reg["size"] == 9 and len(reg["sha256"]) == 64 and reg["filename"] == "fox.png"
    put = rec.calls[1]
    assert put.method == "PUT" and "authorization" not in put.headers and put.content == b"hello png"


def test_failed_upload_names_only_status_and_host(make_client) -> None:
    created = fixture("file_create")["response"]["body"]
    xml = b'<?xml version="1.0"?><Error><Code>AccessDenied</Code><BucketName>private-bucket</BucketName></Error>'

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if str(r.url) == created["upload"]["url"]:
            return httpx.Response(403, content=xml, headers={"content-type": "application/xml"})
        return respond(fixture("file_create"))

    c, _ = make_client(h)
    host = httpx.URL(created["upload"]["url"]).host
    with pytest.raises(vber.PermissionDeniedError) as ei:
        c.files.upload(("fox.png", b"x"), content_type="image/png")
    assert str(ei.value) == f"could not upload the file: HTTP 403 to {host}"
    assert "bucket" not in repr(ei.value.body).lower()


def test_files_upload_rejected(make_client) -> None:
    created = fixture("file_create")["response"]["body"]

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if str(r.url) == created["upload"]["url"]:
            return httpx.Response(200)
        if r.method == "POST":
            return respond(fixture("file_create"))
        return httpx.Response(200, json={**created, "status": "rejected"})

    c, _ = make_client(h)
    with pytest.raises(vber.FileRejectedError):
        c.files.upload(b"x", filename="x.png", content_type="image/png")


def test_ids_are_encoded_and_required(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("error_404_task")))
    with pytest.raises(vber.NotFoundError):
        c.tasks.retrieve("a/b?c")
    assert rec.calls[0].url.raw_path == b"/v1/tasks/a%2Fb%3Fc"
    with pytest.raises(ValueError):
        c.tasks.retrieve("")


def test_unknown_fields_stay_reachable() -> None:
    t = vber.Task.from_dict({**fixture("task_succeeded")["response"]["body"], "brand_new": 1})
    assert t.brand_new == 1 and t.to_dict()["brand_new"] == 1
    with pytest.raises(AttributeError):
        t.not_there  # noqa: B018


def test_async_client() -> None:
    async def main() -> None:
        def h(r: httpx.Request) -> httpx.Response:
            r.read()
            if r.url.path == "/v1/chat/completions":
                return respond(fixture("chat_stream" if json.loads(r.content).get("stream") else "chat_completion"))
            if r.url.path == "/v1/tasks" and r.method == "POST":
                return respond(fixture("task_create_wait"))
            return respond(fixture("task_list"), body={**fixture("task_list")["response"]["body"], "next_cursor": None})

        async with vber.AsyncVber(api_key=KEY, base_url="http://api.test", http_client=httpx.AsyncClient(transport=httpx.MockTransport(h)), max_retries=0) as c:
            out = await c.chat.completions.create(model="dev-chat", messages=MSGS)
            assert out.usage.cost == "0.0001"
            stream = await c.chat.completions.stream(model="dev-chat", messages=MSGS)
            final = await stream.final_completion()
            assert final.choices[0].message.content and stream.usage is not None
            seen = []
            t = await c.tasks.run(model="v", input={"prompt": "x"}, on_update=lambda u: seen.append(u.status))
            assert t.status == "succeeded" and seen == ["succeeded"]
            page = await c.tasks.list(limit=2)
            assert len([x async for x in page]) == 2

    asyncio.run(main())


def test_recorder_type() -> None:
    assert Recorder(lambda r, i: httpx.Response(200)).calls == []


def test_presigned_url_is_sent_byte_for_byte(make_client) -> None:
    created = fixture("file_create")["response"]["body"]
    url = "http://storage.test/up/x.png?X-Amz-Credential=vber%2F20261214%2Fus-east-1%2Fs3%2Faws4_request&X-Amz-Signature=abc"
    body = {**created, "upload": {**created["upload"], "url": url}}

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.host == "storage.test":
            return httpx.Response(200)
        if r.method == "POST":
            return httpx.Response(200, json=body)
        return httpx.Response(200, json={**body, "status": "ready", "url": "http://api.test/v1/files/x"})

    c, rec = make_client(h)
    c.files.upload(b"png", filename="x.png", content_type="image/png")
    assert rec.calls[1].url.raw_path.decode() == url.split("storage.test", 1)[1]


def test_stream_text_sync_and_async(make_client) -> None:
    c, _ = make_client(lambda r, i: respond(fixture("chat_stream")))
    with c.chat.completions.stream(model="dev-chat", messages=MSGS) as s:
        assert isinstance(s, vber.ChatCompletionStream)
        sync_text = list(s.text())
        assert s.usage is not None
    assert sync_text and all(isinstance(t, str) and t for t in sync_text)

    async def main() -> None:
        def h(r: httpx.Request) -> httpx.Response:
            return respond(fixture("chat_stream"))

        async with vber.AsyncVber(api_key=KEY, base_url="http://api.test", http_client=httpx.AsyncClient(transport=httpx.MockTransport(h)), max_retries=0) as ac:
            async with await ac.chat.completions.stream(model="dev-chat", messages=MSGS) as s:
                assert isinstance(s, vber.AsyncChatCompletionStream)
                assert [t async for t in s.text()] == sync_text
                assert s.usage is not None and s.usage.cost == "0.0001"
            with pytest.raises(RuntimeError):
                async for _ in s.text():
                    pass

    asyncio.run(main())


def test_async_streams_mirror_the_sync_ones() -> None:
    def public(cls: type) -> set:
        return {n for n in dir(cls) if not n.startswith("_") or n in ("__enter__", "__exit__", "__iter__")}

    swap = {"__enter__": "__aenter__", "__exit__": "__aexit__", "__iter__": "__aiter__"}
    for sync_cls, async_cls in ((vber.Stream, vber.AsyncStream), (vber.ChatCompletionStream, vber.AsyncChatCompletionStream)):
        missing = {swap.get(n, n) for n in public(sync_cls)} - set(dir(async_cls))
        assert not missing, f"{async_cls.__name__} lacks {missing}"


STORAGE_XML = b"<?xml version='1.0'?><Error><Code>AccessDenied</Code><BucketName>secret-bucket</BucketName><Key>r7d/abc/output.mp4</Key></Error>"


def test_failed_cdn_download_names_only_status_and_host(make_client, tmp_path: Path) -> None:
    done = vber.Task.from_dict(fixture("task_succeeded")["response"]["body"])
    host = httpx.URL(done.output_urls()[0]).host
    c, _ = make_client(lambda r, i: httpx.Response(403, headers={"content-type": "application/xml"}, content=STORAGE_XML))
    for call in (lambda: c.tasks.download(done), lambda: c.tasks.download_to(done, tmp_path / "o.mp4")):
        with pytest.raises(vber.PermissionDeniedError) as ei:
            call()
        e = ei.value
        assert e.message == str(e) == f"could not download the file: HTTP 403 from {host}"
        assert e.status == 403 and e.body is None and b"secret-bucket" not in repr(e).encode()

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.path.endswith("/content"):
            return respond(fixture("video_content"))
        return httpx.Response(404, content=STORAGE_XML)

    c, _ = make_client(h)
    with pytest.raises(vber.NotFoundError, match=r"^could not download the file: HTTP 404 from cdn\.vber\.ai$"):
        c.videos.download_content("task_1")

    async def main() -> None:
        async with vber.AsyncVber(
            api_key=KEY, base_url="http://api.test", max_retries=0,
            http_client=httpx.AsyncClient(transport=httpx.MockTransport(lambda r: httpx.Response(500, content=STORAGE_XML))),
        ) as ac:
            with pytest.raises(vber.InternalServerError) as ei:
                await ac.tasks.download(done)
            assert str(ei.value) == f"could not download the file: HTTP 500 from {host}"

    asyncio.run(main())


def test_failed_api_error_keeps_its_envelope(make_client) -> None:
    body = {"error": {"type": "not_found_error", "code": "resource_not_found", "message": "No such task.", "request_id": "req_9"}}
    c, _ = make_client(lambda r, i: httpx.Response(404, json=body))
    with pytest.raises(vber.NotFoundError) as ei:
        c.videos.download_content("task_1")
    assert ei.value.message == "No such task." and ei.value.request_id == "req_9"


def test_storage_on_the_api_host_name_but_another_port_is_still_storage(make_client) -> None:
    # A local stack serves the API on localhost:7080 and storage on localhost:59100.
    xml = b'<?xml version="1.0"?><Error><Code>NoSuchKey</Code><BucketName>private-bucket</BucketName></Error>'
    c, _ = make_client(lambda r, i: httpx.Response(404, content=xml, headers={"content-type": "application/xml"}))
    body = fixture("task_succeeded")["response"]["body"]
    task = vber.Task.from_dict({**body, "output": {"video_url": "http://api.test:59100/r/v.mp4"}})
    with pytest.raises(vber.NotFoundError) as ei:
        c.tasks.download(task)
    assert str(ei.value) == "could not download the file: HTTP 404 from api.test:59100"
    assert "bucket" not in repr(ei.value.body).lower()


@pytest.mark.parametrize(
    ("url", "host"),
    [
        ("HTTPS://CDN.Example:443/x", "cdn.example"),
        ("https://cdn.example:8443/x", "cdn.example:8443"),
        ("http://CDN.example:80/x", "cdn.example"),
        ("http://cdn.example:443/x", "cdn.example:443"),
        ("http://localhost:59100/x", "localhost:59100"),
        ("https://[2001:DB8::1]:443/x", "[2001:db8::1]"),
        ("http://[2001:db8::1]:8080/x", "[2001:db8::1]:8080"),
        ("https://user:pw@Storage.Test/x", "storage.test"),
    ],
)
def test_transfer_errors_name_the_host_the_same_way_in_every_sdk(url: str, host: str) -> None:
    from vber._http import shown_host

    assert shown_host(httpx.URL(url)) == host


def test_the_api_origin_ignores_case_and_the_default_port(make_client) -> None:
    body = {"error": {"type": "not_found_error", "code": "resource_not_found", "message": "No such file."}}
    c, _ = make_client(lambda r, i: httpx.Response(404, json=body))
    base = fixture("task_succeeded")["response"]["body"]
    task = vber.Task.from_dict({**base, "output": {"video_url": "HTTP://API.TEST:80/v1/files/f/content"}})
    with pytest.raises(vber.NotFoundError) as ei:
        c.tasks.download(task)
    assert ei.value.code == "resource_not_found"
