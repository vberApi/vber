package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 422 idempotency_key_reused: the key was used with a different body. */
public class IdempotencyKeyReusedException extends UnprocessableEntityException {
    private static final long serialVersionUID = 1L;

    public IdempotencyKeyReusedException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
