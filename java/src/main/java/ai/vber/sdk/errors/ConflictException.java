package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/**
 * 409 conflict_error: the first request with this Idempotency-Key is still running
 * (request_in_progress, retried automatically), or the task can no longer be canceled.
 */
public class ConflictException extends ApiException {
    private static final long serialVersionUID = 1L;

    public ConflictException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
