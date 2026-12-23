package ai.vber.sdk;

import com.fasterxml.jackson.databind.JsonNode;
import ai.vber.sdk.errors.ApiException;
import ai.vber.sdk.errors.ConnectionException;
import ai.vber.sdk.internal.Errors;
import ai.vber.sdk.internal.HttpCore;
import ai.vber.sdk.internal.Json;
import ai.vber.sdk.internal.Sse;
import java.io.IOException;
import java.io.InputStream;
import java.io.UncheckedIOException;
import java.util.Iterator;
import java.util.NoSuchElementException;

/**
 * A streamed response; iterate it once inside try-with-resources:
 * {@code try (var s = client.chat().completions().stream(p)) { for (var chunk : s) { ... } }}.
 * An error event is thrown as the matching ApiException (tokens produced until then are charged).
 *
 * @param <T> the event type
 */
public class Stream<T> implements Iterable<T>, AutoCloseable {
    private final InputStream body;
    private final Class<T> type;
    private final ResponseMeta meta;
    private boolean consumed;

    public Stream(InputStream body, Class<T> type, ResponseMeta meta) {
        this.body = body;
        this.type = type;
        this.meta = meta;
    }

    public ResponseMeta meta() {
        return meta;
    }

    /** Hook for subclasses: called with every decoded item. */
    protected void onItem(T item) {
    }

    @Override
    public Iterator<T> iterator() {
        if (consumed) {
            throw new IllegalStateException("a Stream can be iterated only once");
        }
        consumed = true;
        Sse sse = new Sse(body);
        return new Iterator<T>() {
            private T next;
            private boolean done;

            @Override
            public boolean hasNext() {
                if (next != null) {
                    return true;
                }
                if (done) {
                    return false;
                }
                try {
                    while (true) {
                        Sse.Event ev = sse.next();
                        if (ev == null || "[DONE]".equals(ev.data)) {
                            finish();
                            return false;
                        }
                        if (ev.data.isEmpty()) {
                            continue;
                        }
                        JsonNode node = Json.MAPPER.readTree(ev.data);
                        boolean error = "error".equals(ev.event) || (node.hasNonNull("error") && !node.has("object")
                                && (!node.has("type") || "error".equals(node.path("type").asText())));
                        if (error) {
                            finish();
                            ApiException err = Errors.make(null, ev.data, meta.headers());
                            err.attachIdempotencyKey(meta.idempotencyKey());
                            throw err;
                        }
                        next = Json.MAPPER.treeToValue(node, type);
                        onItem(next);
                        return true;
                    }
                } catch (ApiException e) {
                    throw e;
                } catch (IOException e) {
                    finish();
                    ConnectionException lost = new ConnectionException("reading the stream failed: " + HttpCore.reason(e), e);
                    lost.attachIdempotencyKey(meta.idempotencyKey());
                    throw lost;
                }
            }

            @Override
            public T next() {
                if (!hasNext()) {
                    throw new NoSuchElementException();
                }
                T out = next;
                next = null;
                return out;
            }

            private void finish() {
                done = true;
                close();
            }
        };
    }

    /** Stops reading and releases the connection (the request is canceled server-side). */
    @Override
    public void close() {
        try {
            body.close();
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
    }
}
