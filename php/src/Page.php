<?php

declare(strict_types=1);

namespace Vber;

use Vber\Object\ApiObject;
use Vber\Object\ResponseMeta;

/**
 * One page of a cursor-paginated list. `foreach ($page as $item)` walks this page and every
 * following one, fetching lazily; `nextPage()` fetches exactly one more.
 *
 * @template T of ApiObject
 * @implements \IteratorAggregate<int, T>
 */
final class Page implements \IteratorAggregate
{
    /**
     * @param list<T> $data
     * @param \Closure(string): Page<T> $fetch
     */
    public function __construct(
        public readonly array $data,
        /** Cursor of the next page; null on the last page. */
        public readonly ?string $nextCursor,
        private readonly \Closure $fetch,
        public readonly ?ResponseMeta $meta,
    ) {
    }

    /** The request id, X-Cost and rate-limit facts of the request that fetched this page. */
    public function meta(): ?ResponseMeta
    {
        return $this->meta;
    }

    public function hasNextPage(): bool
    {
        return $this->nextCursor !== null && $this->nextCursor !== '';
    }

    /** @return Page<T>|null */
    public function nextPage(): ?Page
    {
        return $this->hasNextPage() ? ($this->fetch)((string) $this->nextCursor) : null;
    }

    /** @return \Generator<int, T> */
    public function getIterator(): \Generator
    {
        $page = $this;
        $i = 0;
        while ($page !== null) {
            foreach ($page->data as $item) {
                yield $i++ => $item;
            }
            $page = $page->nextPage();
        }
    }
}
