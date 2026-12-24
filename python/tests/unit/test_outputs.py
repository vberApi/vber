"""Results of several files: what each file is, the names they are saved under, and saving them all."""

from __future__ import annotations

import asyncio
import dataclasses
import json
from pathlib import Path

import httpx
import pytest

import vber
from vber._types import to_file

from conftest import FIXTURES, KEY, fixture

CASES = json.loads((FIXTURES / "output_files.json").read_text())["cases"]
OBJ_SET = next(c for c in CASES if c["name"].startswith("an OBJ"))
TASK = "/v1/tasks/task_01MAB3P8A4EHQ9SJ7D7PVR0Z8S"


def task_with(output: object, **fields: object) -> vber.Task:
    return vber.Task.from_dict({**fixture("task_succeeded")["response"]["body"], "output": output, **fields})


@pytest.mark.parametrize("case", CASES, ids=lambda c: c["name"])
def test_every_file_is_listed_once_with_a_safe_name(case) -> None:
    task = task_with(case["output"])
    assert [dataclasses.asdict(f) for f in task.output_files()] == case["files"]
    assert task.output_urls() == [f["url"] for f in case["files"]]
    names = [f.filename.lower() for f in task.output_files()]
    assert len(set(names)) == len(names) and not any("/" in n or "\\" in n or n.startswith(".") for n in names)


def test_a_webhook_event_carries_the_same_files() -> None:
    event = json.dumps({"type": "task.succeeded", "id": "evt_1", "object": "event", "created_at": 1, "data": task_with(OBJ_SET["output"]).to_dict()})
    data = vber.webhooks.verify(event, vber.webhooks.sign(event, "whsec_x"), "whsec_x").data
    assert isinstance(data, vber.Task)
    assert [f.filename for f in data.output_files()] == [f["filename"] for f in OBJ_SET["files"]]


def test_download_all_keeps_the_names_a_set_refers_to(make_client, tmp_path: Path) -> None:
    c, rec = make_client(lambda r, i: httpx.Response(200, content=r.url.path.encode()), default_headers={"X-Secret": "s"})
    task = task_with(OBJ_SET["output"])
    saved = c.tasks.download_all(task, tmp_path / "out")
    folder = tmp_path / "out" / task.id
    assert [Path(s.path) for s in saved] == [folder / f["filename"] for f in OBJ_SET["files"]]
    assert (folder / "model.mtl").read_text() == "/r7d/d2/model.mtl" and [s.bytes for s in saved] == [Path(s.path).stat().st_size for s in saved]
    assert sorted(p.name for p in folder.iterdir()) == sorted(f["filename"] for f in OBJ_SET["files"])
    assert all("authorization" not in r.headers and "x-secret" not in r.headers for r in rec.calls)
    # Again: everything is there, nothing is fetched.
    again = c.tasks.download_all(task, tmp_path / "out")
    assert all(s.skipped for s in again) and len(rec.calls) == 5 and [s.path for s in again] == [s.path for s in saved]


@pytest.mark.parametrize("case", [c for c in CASES if "references" in c], ids=lambda c: c["name"])
def test_a_set_opens_from_its_folder(case, make_client, tmp_path: Path) -> None:
    types = {e["url"]: e["content_type"] for e in case["output"]["outputs"]}
    c, _ = make_client(lambda r, i: httpx.Response(200, headers={"content-type": types[str(r.url)]}, content=case["bodies"][str(r.url)].encode()))
    task = task_with(case["output"])
    saved = c.tasks.download_all(task, tmp_path)
    assert [s.bytes for s in saved] == [s.file.size for s in saved]
    for ref in case["references"]:
        assert ref["says"] in (tmp_path / task.id / ref["in"]).read_text("utf-8") and (tmp_path / task.id / ref["finds"]).is_file()


def test_one_failed_file_leaves_the_others_and_a_second_call_fetches_only_it(make_client, tmp_path: Path) -> None:
    broken = {"on": True}

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.path == TASK:
            return httpx.Response(200, json=task.to_dict())
        return httpx.Response(404) if broken["on"] and r.url.path.endswith(("model.mtl", "normal.png")) else httpx.Response(200, content=b"x")

    task = task_with(OBJ_SET["output"])
    c, rec = make_client(h)
    with pytest.raises(vber.DownloadError) as ei:
        c.tasks.download_all(task, tmp_path)
    e = ei.value
    assert [f.filename for f, _ in e.failed] == ["model.mtl", "model_normal.png"] and len(e.saved) == 3 and e.task_id == task.id
    assert isinstance(e.failed[0][1], vber.NotFoundError) and "2 of 5 files" in str(e) and "model.mtl: could not download the file: HTTP 404" in str(e)
    assert sum(r.url.path == TASK for r in rec.calls) == 1, "the links did not change: the task is read again once"
    broken["on"] = False
    before = len(rec.calls)
    saved = c.tasks.download_all(task, tmp_path)
    assert [s.skipped for s in saved] == [True, False, True, False, True] and len(rec.calls) == before + 2


def test_an_expired_link_is_renewed(make_client, tmp_path: Path) -> None:
    def with_sig(sig: str) -> object:
        o = json.loads(json.dumps(OBJ_SET["output"]))
        for f in o["outputs"]:
            f["url"] += f"?sig={sig}"
        o["model_url"] += f"?sig={sig}"
        return o

    def h(r: httpx.Request, i: int) -> httpx.Response:
        if r.url.path == TASK:
            assert r.headers["authorization"] == f"Bearer {KEY}"
            return httpx.Response(200, json=task_with(with_sig("new")).to_dict())
        return httpx.Response(200, content=b"x") if r.url.params["sig"] == "new" else httpx.Response(403)

    c, rec = make_client(h)
    saved = c.tasks.download_all(task_with(with_sig("old")), tmp_path)
    assert len(saved) == 5 and all(s.file.url.endswith("sig=new") for s in saved)
    assert len(rec.calls) == 1 + 1 + 5, "one refusal, one read of the task, then the new links"


def test_a_file_without_an_extension_gets_that_of_its_type(make_client, tmp_path: Path) -> None:
    c, rec = make_client(lambda r, i: httpx.Response(200, headers={"content-type": "model/gltf-binary; x=1"}, content=b"glTF"))
    task = task_with({"model_url": "https://cdn.vber.ai/r7d/a/output"})
    assert Path(c.tasks.download_all(task, tmp_path)[0].path).name == "model.glb"
    assert c.tasks.download_all(task, tmp_path)[0].skipped and (tmp_path / task.id / "model.glb").read_bytes() == b"glTF"


def test_a_cut_download_leaves_no_partial_file(make_client, tmp_path: Path) -> None:
    def cut():
        yield b"half"
        raise httpx.ReadError("reset")

    c, _ = make_client(lambda r, i: httpx.Response(200, content=cut()) if r.url.path.endswith(".obj") else httpx.Response(200, content=b"x"))
    task = task_with(OBJ_SET["output"])
    with pytest.raises(vber.DownloadError) as ei:
        c.tasks.download_all(task, tmp_path)
    assert isinstance(ei.value.failed[0][1], vber.APIConnectionError)
    assert sorted(p.name for p in (tmp_path / task.id).iterdir()) == sorted(f["filename"] for f in OBJ_SET["files"][1:])


def test_nothing_to_download_is_said(make_client, tmp_path: Path) -> None:
    c, _ = make_client(lambda r, i: httpx.Response(500))
    for task, message in (
        (task_with(None, output_expired=True), "they have expired"),
        (task_with({"text": "{}"}), "no result files"),
        (task_with(OBJ_SET["output"], status="failed"), "only succeeded"),
        (task_with(OBJ_SET["output"], id="../../up"), "not a task id"),
    ):
        with pytest.raises(vber.VberError, match=message):
            c.tasks.download_all(task, tmp_path)
    assert list(tmp_path.iterdir()) == []


def test_download_all_async(tmp_path: Path) -> None:
    async def main() -> None:
        http = httpx.AsyncClient(transport=httpx.MockTransport(lambda r: httpx.Response(200, content=b"x")))
        async with vber.AsyncVber(api_key=KEY, base_url="http://api.test", http_client=http) as c:
            saved = await c.tasks.download_all(task_with(OBJ_SET["output"]), tmp_path)
            assert [Path(s.path).name for s in saved] == [f["filename"] for f in OBJ_SET["files"]]

    asyncio.run(main())


def test_uploads_declare_the_types_the_api_knows() -> None:
    for name, mime in {"a.GLB": "model/gltf-binary", "a.obj": "model/obj", "a.stl": "model/stl", "a.fbx": "model/fbx", "a.pdf": "application/pdf", "a.md": "text/markdown", "a.jpeg": "image/jpeg"}.items():
        assert to_file((name, b"x"))[2] == mime
