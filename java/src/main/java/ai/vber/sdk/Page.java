package ai.vber.sdk;

import java.util.Collections;
import java.util.Iterator;
import java.util.List;
import java.util.NoSuchElementException;
import java.util.function.Function;

/**
 * One page of a cursor-paginated list. Iterating it walks this page and every following page,
 * fetching lazily; {@link #nextPage()} fetches exactly one more.
 *
 * @param <T> the item type
 */
public final class Page<T> implements Iterable<T> {
    private final List<T> data;
    private final String nextCursor;
    private final Function<String, Page<T>> fetch;
    private final ResponseMeta meta;

    public Page(List<T> data, String nextCursor, Function<String, Page<T>> fetch, ResponseMeta meta) {
        this.data = data == null ? Collections.emptyList() : Collections.unmodifiableList(data);
        this.nextCursor = nextCursor;
        this.fetch = fetch;
        this.meta = meta;
    }

    public List<T> data() { return data; }

    /** Cursor of the next page; {@code null} on the last page. */
    public String nextCursor() { return nextCursor; }

    public ResponseMeta meta() { return meta; }

    public boolean hasNextPage() {
        return nextCursor != null && !nextCursor.isEmpty();
    }

    public Page<T> nextPage() {
        return hasNextPage() ? fetch.apply(nextCursor) : null;
    }

    @Override
    public Iterator<T> iterator() {
        return new Iterator<T>() {
            private Page<T> page = Page.this;
            private int i;

            @Override
            public boolean hasNext() {
                while (page != null && i >= page.data.size()) {
                    page = page.nextPage();
                    i = 0;
                }
                return page != null;
            }

            @Override
            public T next() {
                if (!hasNext()) {
                    throw new NoSuchElementException();
                }
                return page.data.get(i++);
            }
        };
    }
}
