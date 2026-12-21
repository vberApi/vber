package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/**
 * 429 queue_full: the task queue of the concurrency pool is full; nothing was created or charged.
 * {@code details()} names the pool ({@code category}, {@code model}) with {@code queued} and
 * {@code queue_limit}. Retry after {@code retryAfter()}, or cancel queued tasks of that pool.
 */
public class QueueFullException extends RateLimitException {
    private static final long serialVersionUID = 1L;

    public QueueFullException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
