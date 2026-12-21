import type { ResponseMeta } from './types.js';

/**
 * One page of a cursor-paginated list. `for await (const item of page)` walks this page and every
 * following one, fetching lazily; `getNextPage()` fetches exactly one more.
 */
export class Page<T> implements AsyncIterable<T> {
  constructor(
    readonly data: T[],
    /** Cursor of the next page; `null` on the last page. */
    readonly nextCursor: string | null,
    private readonly fetchNext: (cursor: string) => Promise<Page<T>>,
    readonly _meta: ResponseMeta,
  ) {}

  hasNextPage(): boolean {
    return this.nextCursor !== null && this.nextCursor !== '';
  }

  async getNextPage(): Promise<Page<T> | null> {
    return this.hasNextPage() ? this.fetchNext(this.nextCursor!) : null;
  }

  async *[Symbol.asyncIterator](): AsyncIterator<T> {
    let page: Page<T> | null = this;
    while (page) {
      yield* page.data;
      page = await page.getNextPage();
    }
  }
}
