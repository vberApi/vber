"""Webhook signature verification (``X-Vber-Signature``)."""

from __future__ import annotations

import hashlib
import hmac
import json
import os
import time
from typing import Any, Dict, List, Mapping, Optional, Sequence, Union

from ._errors import WebhookVerificationError
from ._models import BalanceLowEvent, TaskEvent, WebhookEvent, WebhookTestEvent

SIGNATURE_HEADER = "X-Vber-Signature"

__all__ = ["SIGNATURE_HEADER", "verify", "sign", "Webhooks"]

def _header(src: Union[str, Mapping[str, Any], None]) -> Optional[str]:
    if src is None or isinstance(src, str):
        return src
    for k, v in src.items():
        if k.lower() == SIGNATURE_HEADER.lower():
            return ",".join(v) if isinstance(v, (list, tuple)) else str(v)
    return None


def _hmac(secret: str, ts: str, body: bytes) -> str:
    return hmac.new(secret.encode(), ts.encode() + b"." + body, hashlib.sha256).hexdigest()


def verify(
    payload: Union[str, bytes],
    signature: Union[str, Mapping[str, Any], None],
    secret: Union[str, Sequence[str], None] = None,
    *,
    tolerance: int = 300,
    now: Optional[int] = None,
) -> WebhookEvent:
    """Verifies ``t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`` over the RAW body and parses the event.

    ``signature`` is the header value or the request headers. Several ``v1`` entries (and several
    secrets) are accepted during a rotation. ``secret`` defaults to ``VBER_WEBHOOK_SECRET``.
    Deliveries are at-least-once: de-duplicate on ``X-Event-Id`` (equal to ``event.id``).
    """
    if secret is None:
        secret = os.environ.get("VBER_WEBHOOK_SECRET")
    secrets: List[str] = [s for s in ([secret] if isinstance(secret, str) else list(secret or [])) if s]
    if not secrets:
        raise WebhookVerificationError("no webhook secret: pass secret= or set VBER_WEBHOOK_SECRET")
    header = _header(signature)
    if not header:
        raise WebhookVerificationError(f"missing {SIGNATURE_HEADER} header")
    ts: Optional[str] = None
    candidates: List[str] = []
    for part in header.split(","):
        k, _, v = part.strip().partition("=")
        if k == "t":
            ts = v
        elif k == "v1" and v:
            candidates.append(v.lower())
    if not ts or not ts.isdigit() or not candidates:
        raise WebhookVerificationError("malformed signature header")
    current = int(time.time()) if now is None else now
    if tolerance > 0 and abs(current - int(ts)) > tolerance:
        raise WebhookVerificationError("signature timestamp is outside the tolerance (replayed or clock skew)")
    body = payload.encode() if isinstance(payload, str) else bytes(payload)
    ok = False
    for s in secrets:
        expected = _hmac(s, ts, body)
        for c in candidates:
            ok = hmac.compare_digest(c, expected) or ok
    if not ok:
        raise WebhookVerificationError("signature does not match")
    try:
        data: Dict[str, Any] = json.loads(body)
    except ValueError:
        raise WebhookVerificationError("the signed body is not JSON") from None
    kind = data.get("type")
    if kind == "balance.low":
        return BalanceLowEvent.from_dict(data)
    if kind == "webhook.test":
        return WebhookTestEvent.from_dict(data)
    return TaskEvent.from_dict(data)


def sign(payload: Union[str, bytes], secret: str, timestamp: Optional[int] = None) -> str:
    """A signature header for ``payload`` — for tests of your own webhook handler."""
    ts = str(int(time.time()) if timestamp is None else timestamp)
    body = payload.encode() if isinstance(payload, str) else bytes(payload)
    return f"t={ts},v1={_hmac(secret, ts, body)}"


class Webhooks:
    """``client.webhooks``: the verifier bound to the client's ``webhook_secret``."""

    def __init__(self, secret: Union[str, Sequence[str], None]) -> None:
        self._secret = secret

    def verify(self, payload: Union[str, bytes], signature: Union[str, Mapping[str, Any], None], *, tolerance: int = 300, now: Optional[int] = None) -> WebhookEvent:
        return verify(payload, signature, self._secret, tolerance=tolerance, now=now)

    def sign(self, payload: Union[str, bytes], secret: str, timestamp: Optional[int] = None) -> str:
        return sign(payload, secret, timestamp)
