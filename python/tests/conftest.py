"""Shared helpers: the recorded fixtures (sdks/fixtures) served through httpx.MockTransport."""

from __future__ import annotations

import base64
import json
from pathlib import Path
from typing import Any, Callable, Dict, List

import httpx
import pytest

ROOT = Path(__file__).resolve().parents[2]
FIXTURES = ROOT / "fixtures"
SPEC = ROOT / "spec" / "openapi.json"
KEY = "sk-vb-UnitTestKey000000000000000000000000000000"


def fixture(name: str) -> Dict[str, Any]:
    return json.loads((FIXTURES / f"{name}.json").read_text())


def respond(fx: Dict[str, Any], **overrides: Any) -> httpx.Response:
    r = {**fx.get("response", fx), **overrides}
    headers = r.get("headers", {})
    if "body" in r:
        return httpx.Response(r["status"], headers=headers, content=json.dumps(r["body"]).encode())
    if "body_text" in r:
        return httpx.Response(r["status"], headers=headers, content=r["body_text"].encode())
    if "body_base64" in r:
        return httpx.Response(r["status"], headers=headers, content=base64.b64decode(r["body_base64"]))
    return httpx.Response(r["status"], headers=headers)


class Recorder:
    """A MockTransport handler that records every request."""

    def __init__(self, handler: Callable[[httpx.Request, int], httpx.Response]) -> None:
        self.handler = handler
        self.calls: List[httpx.Request] = []

    def __call__(self, request: httpx.Request) -> httpx.Response:
        request.read()
        self.calls.append(request)
        return self.handler(request, len(self.calls) - 1)

    def json(self, i: int) -> Any:
        return json.loads(self.calls[i].content)


@pytest.fixture
def make_client():
    import vber

    def make(handler: Callable[[httpx.Request, int], httpx.Response], **kw: Any):
        rec = Recorder(handler)
        kw.setdefault("max_retries", 0)
        client = vber.Vber(api_key=kw.pop("api_key", KEY), base_url="http://api.test", http_client=httpx.Client(transport=httpx.MockTransport(rec)), **kw)
        return client, rec

    return make
