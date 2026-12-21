"""Cursor pagination: iterate a page to walk it and every following page lazily."""

from __future__ import annotations

from typing import AsyncIterator, Awaitable, Callable, Generic, Iterator, List, Optional, TypeVar

from ._models import ResponseMeta

T = TypeVar("T")

__all__ = ["SyncPage", "AsyncPage"]


class SyncPage(Generic[T]):
    def __init__(self, data: List[T], next_cursor: Optional[str], fetch: Callable[[str], "SyncPage[T]"], meta: Optional[ResponseMeta]) -> None:
        self.data = data
        self.next_cursor = next_cursor
        """Cursor of the next page; ``None`` on the last page."""
        self.meta = meta
        self._fetch = fetch

    def has_next_page(self) -> bool:
        return bool(self.next_cursor)

    def get_next_page(self) -> Optional["SyncPage[T]"]:
        return self._fetch(self.next_cursor) if self.next_cursor else None

    def __iter__(self) -> Iterator[T]:
        page: Optional[SyncPage[T]] = self
        while page is not None:
            yield from page.data
            page = page.get_next_page()


class AsyncPage(Generic[T]):
    def __init__(self, data: List[T], next_cursor: Optional[str], fetch: Callable[[str], Awaitable["AsyncPage[T]"]], meta: Optional[ResponseMeta]) -> None:
        self.data = data
        self.next_cursor = next_cursor
        self.meta = meta
        self._fetch = fetch

    def has_next_page(self) -> bool:
        return bool(self.next_cursor)

    async def get_next_page(self) -> Optional["AsyncPage[T]"]:
        return await self._fetch(self.next_cursor) if self.next_cursor else None

    async def __aiter__(self) -> AsyncIterator[T]:
        page: Optional[AsyncPage[T]] = self
        while page is not None:
            for item in page.data:
                yield item
            page = await page.get_next_page()
