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


def test_quote_states_charge_basis_and_max_cost_estimate(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("task_quote" if r.url.path == "/v1/tasks" else "chat_quote")))
    q = c.tasks.quote(model="v", input={"prompt": "x"}, max_cost_estimate="5.0000")
    assert rec.json(0)["max_cost_estimate"] == "5.0000" and rec.json(0)["dry_run"] is True
    assert q.charge_basis == "actual_usage" and q.max_cost_estimate == "5.0000"
    assert c.chat.completions.quote(model="dev-chat", messages=MSGS).max_cost_estimate is None


def test_max_cost_estimate_reaches_every_billable_call(make_client, tmp_path: Path) -> None:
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
    c.chat.completions.create(model="dev-chat", messages=MSGS, max_cost_estimate=cap)
    c.chat.completions.stream(model="dev-chat", messages=MSGS, max_cost_estimate=cap).final_completion()
    c.embeddings.create(model="e", input="x", max_cost_estimate=cap)
    c.images.generate(model="i", prompt="x", max_cost_estimate=cap)
    c.images.edit(model="i", prompt="x", image="https://example.com/a.png", max_cost_estimate=cap)
    c.images.edit(model="i", prompt="x", image=b"\x01", max_cost_estimate=cap)
    c.audio.speech.create(model="s", input="x", voice="v", max_cost_estimate=cap)
    c.audio.transcriptions.create(file=b"\x01", model="t", max_cost_estimate=cap)
    c.tasks.create(model="v", input={"prompt": "x"}, max_cost_estimate=cap)
    c.videos.create(model="v", prompt="x", max_cost_estimate=cap)
    c.videos.create(model="v", prompt="x", input_reference=b"\x01", max_cost_estimate=cap)
    c.messages.create(model="dev-chat", max_tokens=8, messages=MSGS, max_cost_estimate=cap)
    c.responses.create(model="dev-chat", input="x", max_cost_estimate=cap)
    assert len(rec.calls) == 13
    for i, call in enumerate(rec.calls):
        if call.headers["content-type"].startswith("multipart/form-data"):
            assert b'name="max_cost_estimate"\r\n\r\n0.5000\r\n' in call.content, call.url.path
        else:
            assert rec.json(i)["max_cost_estimate"] == cap, call.url.path


def test_max_cost_estimate_exceeded_is_typed_and_not_retried(make_client) -> None:
    c, rec = make_client(lambda r, i: respond(fixture("error_402_max_cost_estimate")), max_retries=2)
    with pytest.raises(vber.MaxCostEstimateExceededError) as ei:
        c.images.generate(model="i", prompt="x", max_cost_estimate="0.0001")
    e = ei.value
    assert isinstance(e, vber.BillingError)
    assert (e.status, e.code, e.param) == (402, "max_cost_estimate_exceeded", "max_cost_estimate")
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
    # The quote stays beside the charge once the task is terminal; no max_cost_estimate was set.
    # It is an estimate, not a cap, so the charge may differ from it.
    assert t.cost is not None and t.cost_estimate is not None and t.max_cost_estimate is None
    assert vber.Task.from_dict({**done, "max_cost_estimate": "0.5000"}).max_cost_estimate == "0.5000"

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


def test_output_urls_order_each_once() -> None:
    t = vber.Task.from_dict({**fixture("task_succeeded")["response"]["body"], "output": {"thumbnail_url": "https://c/t.jpg", "last_frame_url": "https://c/t.jpg", "video_url": "https://c/v.mp4", "image_url": "https://c/1.png", "image_urls": ["https://c/1.png"], "seed": 7}})
    assert t.output_urls() == ["https://c/v.mp4", "https://c/1.png", "https://c/t.jpg"]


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


LIBRARY = dict(purpose="library", folder="characters/fox", tags=["reference"])
FOX_PNG = b"test"  # the bytes whose SHA-256 the library fixtures carry


def test_files_list_filters_types_and_pagination(make_client) -> None:
    first = fixture("file_list")
    last = {**first["response"]["body"], "data": first["response"]["body"]["data"][:1], "next_cursor": None}
    c, rec = make_client(lambda r, i: respond(first, body=last) if "cursor" in r.url.params else respond(first))
    page = c.files.list(limit=2, folder="", recursive=True, type="image", tag="reference", q="fox")
    assert rec.calls[0].method == "GET" and rec.calls[0].url.path == "/v1/files"
    assert dict(rec.calls[0].url.params) == {"limit": "2", "folder": "", "recursive": "true", "type": "image", "tag": "reference", "q": "fox"}
    assert isinstance(page, vber.SyncPage) and page.meta.request_id == first["response"]["headers"]["X-Request-Id"]
    fox, run = page.data
    assert isinstance(fox, vber.FileObject) and (fox.purpose, fox.folder, fox.tags) == ("library", "characters/fox", ["reference"])
    assert fox.sha256 == first["response"]["body"]["data"][0]["sha256"] and fox.expires_at is None
    assert isinstance(fox.media, vber.FileMedia) and (fox.media.width, fox.media.height, fox.media.duration_seconds, fox.media.fps) == (8, 8, None, None)
    assert (run.folder, run.tags, run.media.duration_seconds, run.media.fps) == ("", [], 4.0, 24.0)

    assert [f.id for f in page] == [fox.id, run.id, fox.id]
    assert len(rec.calls) == 2
    assert dict(rec.calls[1].url.params) == {**dict(rec.calls[0].url.params), "cursor": first["response"]["body"]["next_cursor"]}

    c.files.list()
    assert rec.calls[-1].url.query == b"", "no filter given: none sent"
    c.files.list(recursive=False)
    assert rec.calls[-1].url.query == b"recursive=false"


def test_files_update_delete_usage(make_client) -> None:
    upd, dele, usage = fixture("file_update"), fixture("file_delete"), fixture("file_usage")
    c, rec = make_client(lambda r, i: respond({"PATCH": upd, "DELETE": dele, "GET": usage}[r.method]))
    fid = upd["response"]["body"]["id"]

    f = c.files.update(fid, **upd["request"]["body"])
    assert (rec.calls[0].method, rec.calls[0].url.path) == ("PATCH", upd["request"]["path"]) and rec.json(0) == upd["request"]["body"]
    assert isinstance(f, vber.FileObject) and (f.filename, f.folder, f.tags) == ("fox-front.png", "characters/approved", ["reference", "approved"])
    c.files.update(fid, folder="")
    assert rec.json(1) == {"folder": ""}, "only the member given, and the top level is sendable"
    c.files.update(fid, tags=[], timeout=5)
    assert rec.json(2) == {"tags": []}

    d = c.files.delete(fid)
    assert (rec.calls[3].method, rec.calls[3].url.path) == ("DELETE", dele["request"]["path"]) and rec.calls[3].content == b""
    assert isinstance(d, vber.FileDeleted) and (d.id, d.object, d.deleted) == (fid, "file.deleted", True)

    u = c.files.usage()
    assert (rec.calls[4].method, rec.calls[4].url.path) == ("GET", "/v1/files/usage")
    assert isinstance(u, vber.FileUsage) and (u.object, u.bytes_used, u.bytes_limit, u.files) == ("file.usage", 1048644, 1073741824, 2)
    assert all(isinstance(x, vber.FileUsageFolder) for x in u.folders)
    assert [(x.path, x.files, x.bytes) for x in u.folders] == [("", 1, 1048576), ("characters/fox", 1, 68)]
    assert (u.enabled, u.enabled_at, u.min_paid, u.paid, u.eligible) == (True, 1797816000, "10.0000", "25.0000", True)


def test_files_enable(make_client) -> None:
    fx = fixture("file_enable")
    c, rec = make_client(lambda r, i: respond(fx))
    u = c.files.enable()
    assert (rec.calls[0].method, rec.calls[0].url.path, rec.calls[0].content) == ("POST", "/v1/files/enable", b"")
    assert isinstance(u, vber.FileUsage) and (u.object, u.enabled, u.enabled_at, u.eligible, u.files) == ("file.usage", True, 1797816000, True, 0)
    assert isinstance(u.min_paid, str) and isinstance(u.paid, str), "money stays a decimal string"

    # Not paid enough in total: refused, and the message names both amounts.
    refused = fixture("error_400_library_not_eligible")
    c, rec = make_client(lambda r, i: respond(refused))
    with pytest.raises(vber.BadRequestError) as ei:
        c.files.enable()
    assert (ei.value.code, ei.value.param) == ("invalid_parameter", None) and "$10.0000 in total" in str(ei.value)


def test_upload_never_opens_the_library(make_client) -> None:
    closed = fixture("error_400_library_not_open")
    c, rec = make_client(lambda r, i: respond(closed))
    with pytest.raises(vber.BadRequestError) as ei:
        c.files.upload(("fox.png", FOX_PNG), content_type="image/png", **LIBRARY)
    assert (ei.value.code, ei.value.param) == ("invalid_parameter", "purpose")
    assert [(r.method, r.url.path) for r in rec.calls] == [("POST", "/v1/files")], "opening the library is the account's own act"


def test_file_download_follows_redirect_without_key(make_client) -> None:
    redirect = fixture("file_content")

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.path.endswith("/content"):
            return respond(redirect)
        return httpx.Response(200, headers={"content-type": "image/png"}, content=b"abc")

    c, rec = make_client(h, default_headers={"X-Secret": "s"})
    out = c.files.download_content("file_01MAB3PDGVF13BC6QRF30W7B7G")
    assert rec.calls[0].url.path == redirect["request"]["path"]
    assert rec.calls[0].headers["authorization"] == f"Bearer {KEY}" and rec.calls[0].headers["x-secret"] == "s"
    assert str(rec.calls[1].url) == redirect["response"]["headers"]["Location"]
    assert "authorization" not in rec.calls[1].headers and "x-secret" not in rec.calls[1].headers and "idempotency-key" not in rec.calls[1].headers
    assert isinstance(out, vber.BinaryResponse) and out.content == b"abc" and out.content_type == "image/png"


def test_file_download_without_a_redirect(make_client) -> None:
    c, rec = make_client(lambda r, i: httpx.Response(404))
    with pytest.raises(vber.NotFoundError) as ei:
        c.files.download_content("file_1")
    assert ei.value.message == "no content for this file" and ei.value.status == 404 and len(rec.calls) == 1

    body = {"error": {"type": "not_found_error", "code": "resource_not_found", "message": "No such file.", "request_id": "req_9"}}
    c, _ = make_client(lambda r, i: httpx.Response(404, json=body))
    with pytest.raises(vber.NotFoundError) as ei:
        c.files.download_content("file_1")
    assert ei.value.message == "No such file." and ei.value.request_id == "req_9", "the API's own envelope is kept"

    c, rec = make_client(lambda r, i: httpx.Response(200, content=b"not a redirect"))
    with pytest.raises(vber.VberError, match=r"^expected a redirect to the file, got HTTP 200$"):
        c.files.download_content("file_1")
    assert len(rec.calls) == 1


def test_failed_file_download_names_only_status_and_host(make_client) -> None:
    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.path.endswith("/content"):
            return respond(fixture("file_content"))
        return httpx.Response(403, content=b"<Error><BucketName>secret-bucket</BucketName></Error>")

    c, _ = make_client(h)
    with pytest.raises(vber.PermissionDeniedError, match=r"^could not download the file: HTTP 403 from storage\.vber\.ai$"):
        c.files.download_content("file_1")


def test_files_create_with_library_options(make_client) -> None:
    fx = fixture("file_create_library")
    c, rec = make_client(lambda r, i: respond(fx))
    f = c.files.create(**fx["request"]["body"])
    assert rec.json(0) == fx["request"]["body"]
    assert (f.purpose, f.folder, f.tags, f.status) == ("library", "characters/fox", ["reference"], "pending")
    assert f.expires_at is None and isinstance(f.upload, vber.FileUpload) and f.media is None
    dup = vber.FileObject.from_dict(fixture("file_create_duplicate")["response"]["body"])
    assert dup.upload is None and dup.status == "ready" and dup.media.width == 8


def test_files_upload_to_the_library(make_client) -> None:
    fx = fixture("file_create_library")
    created = fx["response"]["body"]
    gets = {"n": 0}

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if str(r.url) == created["upload"]["url"]:
            return httpx.Response(200)
        if r.method == "POST":
            return respond(fx)
        gets["n"] += 1
        return httpx.Response(200, json={k: v for k, v in created.items() if k != "upload"} | {"status": "ready" if gets["n"] >= 2 else "pending"})

    c, rec = make_client(h, default_headers={"X-Secret": "s"})
    f = c.files.upload(("fox.png", FOX_PNG), content_type="image/png", **LIBRARY)
    assert rec.json(0) == {**fx["request"]["body"], "size": len(FOX_PNG)}
    assert rec.json(0)["sha256"] == __import__("hashlib").sha256(FOX_PNG).hexdigest()
    put = rec.calls[1]
    assert put.method == "PUT" and str(put.url) == created["upload"]["url"] and put.content == FOX_PNG
    assert "authorization" not in put.headers and "x-secret" not in put.headers
    assert [r.method for r in rec.calls] == ["POST", "PUT", "GET", "GET"]
    assert f.status == "ready" and f.purpose == "library" and f.expires_at is None


def test_files_upload_deduplicated_sends_nothing(make_client) -> None:
    dup = fixture("file_create_duplicate")
    c, rec = make_client(lambda r, i: respond(dup))
    f = c.files.upload(("fox.png", FOX_PNG), content_type="image/png", **LIBRARY)
    assert len(rec.calls) == 1 and rec.calls[0].method == "POST", "no PUT and no GET: the library holds these bytes"
    assert rec.json(0) == {**dup["request"]["body"], "size": len(FOX_PNG)}
    assert f.id == dup["response"]["body"]["id"] and f.status == "ready" and f.upload is None
    assert f.meta.request_id == dup["response"]["headers"]["X-Request-Id"]

    # Held by the library but not checked yet: nothing is sent, the readiness wait still runs.
    pending = {**dup["response"]["body"], "status": "pending", "url": None}
    c, rec = make_client(lambda r, i: respond(dup, body=pending) if r.method == "POST" else respond(dup))
    assert c.files.upload(("fox.png", FOX_PNG), content_type="image/png", **LIBRARY).status == "ready"
    assert [r.method for r in rec.calls] == ["POST", "GET"]
    c, rec = make_client(lambda r, i: respond(dup, body=pending))
    assert c.files.upload(("fox.png", FOX_PNG), content_type="image/png", wait_ready=False, **LIBRARY).status == "pending"
    assert len(rec.calls) == 1


def test_one_off_upload_is_unchanged(make_client) -> None:
    created = fixture("file_create")["response"]["body"]

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if str(r.url) == created["upload"]["url"]:
            return httpx.Response(200)
        if r.method == "POST":
            return respond(fixture("file_create"))
        return httpx.Response(200, json={**created, "upload": None, "status": "ready"})

    c, rec = make_client(h)
    f = c.files.upload(("fox.png", b"hello png"), content_type="image/png")
    assert set(rec.json(0)) == {"filename", "content_type", "size", "sha256"}
    assert f.expires_at == created["expires_at"] and f.purpose is None and f.folder is None and f.tags is None

    # No upload instructions for a one-off input is still an error, not a silent success.
    c, rec = make_client(lambda r, i: respond(fixture("file_create_duplicate")))
    with pytest.raises(vber.VberError, match="no upload instructions"):
        c.files.upload(("fox.png", b"hello png"), content_type="image/png")
    assert len(rec.calls) == 1


def test_async_files_library() -> None:
    dup, lst, redirect = fixture("file_create_duplicate"), fixture("file_list"), fixture("file_content")
    calls: list = []

    def h(r: httpx.Request) -> httpx.Response:
        r.read()
        calls.append(r)
        if r.url.host == "storage.vber.ai":
            return httpx.Response(200, content=b"abc")
        if r.url.path.endswith("/content"):
            return respond(redirect)
        if r.url.path == "/v1/files/usage":
            return respond(fixture("file_usage"))
        if r.url.path == "/v1/files/enable":
            return respond(fixture("file_enable"))
        if r.method == "POST":
            return respond(dup)
        if r.method == "PATCH":
            return respond(fixture("file_update"))
        if r.method == "DELETE":
            return respond(fixture("file_delete"))
        if "cursor" in r.url.params:
            return respond(lst, body={**lst["response"]["body"], "next_cursor": None})
        return respond(lst)

    async def main() -> None:
        async with vber.AsyncVber(api_key=KEY, base_url="http://api.test", http_client=httpx.AsyncClient(transport=httpx.MockTransport(h)), max_retries=0) as c:
            f = await c.files.upload(("fox.png", FOX_PNG), content_type="image/png", **LIBRARY)
            assert f.status == "ready" and [r.method for r in calls] == ["POST"]
            page = await c.files.list(folder="", limit=2)
            assert isinstance(page, vber.AsyncPage) and len([x async for x in page]) == 4
            assert calls[1].url.query == b"folder=&limit=2" and calls[2].url.params["cursor"] == lst["response"]["body"]["next_cursor"]
            assert (await c.files.update(f.id, folder="")).folder == "characters/approved" and json.loads(calls[3].content) == {"folder": ""}
            assert (await c.files.usage()).folders[1].path == "characters/fox"
            opened = await c.files.enable()
            assert isinstance(opened, vber.FileUsage) and opened.enabled and (calls[-1].method, calls[-1].url.path) == ("POST", "/v1/files/enable")
            out = await c.files.download_content(f.id)
            assert out.content == b"abc" and "authorization" not in calls[-1].headers
            assert (await c.files.delete(f.id)).deleted is True

    asyncio.run(main())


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


def test_result_downloads_follow_at_most_five_redirects_never_https_to_http(make_client, tmp_path: Path) -> None:
    def hops(r: httpx.Request, i: int) -> httpx.Response:
        n = int(r.url.params.get("n", "0"))
        if n > 0:
            return httpx.Response(302, headers={"location": f"/r?n={n - 1}&sig=secret"})
        return httpx.Response(200, content=b"file")

    base = fixture("task_succeeded")["response"]["body"]

    def task(url: str) -> vber.Task:
        return vber.Task.from_dict({**base, "output": {"video_url": url}})

    c, rec = make_client(hops)
    assert c.tasks.download(task("https://CDN.Example/r?n=5")).content == b"file"
    assert len(rec.calls) == 6 and all("authorization" not in r.headers for r in rec.calls)
    assert c.tasks.download_to(task("https://cdn.example/r?n=5"), tmp_path / "o.mp4") == 4
    with pytest.raises(vber.VberError, match=r"^too many redirects downloading the file from cdn\.example$"):
        c.tasks.download(task("https://cdn.example/r?n=6"))

    c, rec = make_client(lambda r, i: httpx.Response(302, headers={"location": "http://cdn.example:8080/o.mp4?sig=secret"}), max_retries=2)
    with pytest.raises(vber.VberError, match=r"^refusing a redirect from https to http downloading the file from cdn\.example$"):
        c.tasks.download(task("https://cdn.example/o.mp4"))
    assert len(rec.calls) == 1, "a refused redirect is neither followed nor retried"

    def up(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.scheme == "http":
            return httpx.Response(302, headers={"location": "https://cdn.example/o.mp4"})
        return httpx.Response(200, content=b"ok")

    c, _ = make_client(up)
    assert c.tasks.download(task("http://cdn.example/o.mp4")).content == b"ok"

    async def main() -> None:
        async with vber.AsyncVber(
            api_key=KEY, base_url="http://api.test", max_retries=0,
            http_client=httpx.AsyncClient(transport=httpx.MockTransport(lambda r: httpx.Response(302, headers={"location": "http://cdn.example/o.mp4"}))),
        ) as ac:
            with pytest.raises(vber.VberError, match="from https to http"):
                await ac.tasks.download(task("https://cdn.example/o.mp4"))
            with pytest.raises(vber.VberError, match="from https to http"):
                await ac.tasks.download_to(task("https://cdn.example/o.mp4"), tmp_path / "a.mp4")

    asyncio.run(main())
