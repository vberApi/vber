"""Exact money helpers: USD decimal strings <-> integer nano-dollars. Never use floats for money."""

from __future__ import annotations

import re

__all__ = ["to_nano_usd", "format_usd"]

_NANO = 1_000_000_000
_STEP = 100_000  # $0.0001 in nano-dollars
_PATTERN = re.compile(r"^(-)?(\d+)(?:\.(\d{1,9}))?$")


def to_nano_usd(amount: str) -> int:
    """``to_nano_usd("1.3955") == 1_395_500_000``: parse a ``cost``, ``balance`` or price exactly."""
    m = _PATTERN.match(amount.strip())
    if not m:
        raise ValueError(f"not a USD amount: {amount!r}")
    value = int(m.group(2)) * _NANO + int((m.group(3) or "").ljust(9, "0"))
    return -value if m.group(1) else value


def format_usd(nano: int) -> str:
    """Formats like the platform: 4 decimals, rounded up to the next $0.0001 (towards +inf)."""
    units = -((-nano) // _STEP)  # ceiling division
    sign = "-" if units < 0 else ""
    units = abs(units)
    return f"{sign}{units // 10_000}.{units % 10_000:04d}"
