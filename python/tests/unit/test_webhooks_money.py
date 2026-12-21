from __future__ import annotations

import pytest

import vber
from conftest import fixture
from vber import webhooks

V = fixture("webhook")


def test_verify_vector() -> None:
    ev = webhooks.verify(V["body"], V["signature"], V["secret"], now=V["timestamp"])
    assert isinstance(ev, vber.TaskEvent) and ev.id == V["event_id"] and ev.type == "task.succeeded"
    assert isinstance(ev.data, vber.Task)


def test_bytes_and_header_mapping() -> None:
    webhooks.verify(V["body"].encode(), {"X-Vber-Signature": V["signature"], "X-Event-Id": V["event_id"]}, V["secret"], now=V["timestamp"])
    webhooks.verify(V["body"], {"x-vber-signature": V["signature"]}, V["secret"], now=V["timestamp"])


def test_rotation() -> None:
    webhooks.verify(V["body"], V["signature_rotating"], V["secret"], now=V["timestamp"])
    webhooks.verify(V["body"], V["signature_rotating"], V["retired_secret"], now=V["timestamp"])
    webhooks.verify(V["body"], V["signature"], ["whsec_other", V["secret"]], now=V["timestamp"])


@pytest.mark.parametrize(
    "body,sig,secret",
    [
        (V["body"], V["signature_tampered"], V["secret"]),
        (V["body"] + " ", V["signature"], V["secret"]),
        (V["body"], V["signature"], "whsec_wrong"),
    ],
)
def test_rejects(body: str, sig: str, secret: str) -> None:
    with pytest.raises(vber.WebhookVerificationError):
        webhooks.verify(body, sig, secret, now=V["timestamp"])


def test_tolerance_and_malformed(monkeypatch: pytest.MonkeyPatch) -> None:
    with pytest.raises(vber.WebhookVerificationError, match="tolerance"):
        webhooks.verify(V["body"], V["signature"], V["secret"], now=V["timestamp"] + 301)
    webhooks.verify(V["body"], V["signature"], V["secret"], now=V["timestamp"] + 10_000, tolerance=0)
    for bad in (None, "v1=abc", f"t={V['timestamp']}"):
        with pytest.raises(vber.WebhookVerificationError):
            webhooks.verify(V["body"], bad, V["secret"])
    monkeypatch.delenv("VBER_WEBHOOK_SECRET", raising=False)
    with pytest.raises(vber.WebhookVerificationError, match="no webhook secret"):
        webhooks.verify(V["body"], V["signature"], now=V["timestamp"])
    monkeypatch.setenv("VBER_WEBHOOK_SECRET", V["secret"])
    webhooks.verify(V["body"], V["signature"], now=V["timestamp"])


def test_sign_and_client_binding() -> None:
    assert webhooks.sign(V["body"], V["secret"], V["timestamp"]) == V["signature"]
    c = vber.Vber(api_key=None, webhook_secret=V["secret"])
    assert c.webhooks.verify(V["body"], V["signature"], now=V["timestamp"]).id == V["event_id"]


def test_money() -> None:
    assert vber.to_nano_usd("1.3955") == 1_395_500_000
    assert vber.to_nano_usd("0.1289652") == 128_965_200
    assert vber.to_nano_usd("-4.2310") == -4_231_000_000
    with pytest.raises(ValueError):
        vber.to_nano_usd("1e3")
    with pytest.raises(ValueError):
        vber.to_nano_usd("0.1234567891")
    assert vber.format_usd(1_395_400_001) == "1.3955"
    assert vber.format_usd(0) == "0.0000"
    assert vber.format_usd(-4_231_000_000) == "-4.2310"
    assert vber.format_usd(sum(map(vber.to_nano_usd, ["0.2351", "0.0001", "1.3955"]))) == "1.6307"


def test_sse_decoder_edges() -> None:
    d = vber.SSEDecoder()
    out = []
    for chunk in [b": keep-alive\r\n", b"event: message_start\r", b"\ndata: {\"a\":", b"1}\r\n\r\n", b"data: line1\ndata: line2\n\n", "data: 紅狐".encode()[:8], "data: 紅狐".encode()[8:]]:
        out += d.feed(chunk)
    out += d.close()
    assert [(e.event, e.data) for e in out] == [("message_start", '{"a":1}'), (None, "line1\nline2"), (None, "紅狐")]


def test_version() -> None:
    import re
    from pathlib import Path

    pyproject = (Path(__file__).resolve().parents[2] / "pyproject.toml").read_text()
    m = re.search(r'^version = "([^"]+)"', pyproject, re.M)
    assert m is not None and vber.__version__ == m.group(1)
