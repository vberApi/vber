package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/**
 * 429 rate_limit_error: the concurrency pool of a synchronous request is full (or its limit is 0:
 * the model is not available to this account), or the API key's own concurrency limit is reached
 * ({@code details()} then names no pool); abuse-protection rate, too many rejections.
 */
public class RateLimitException extends ApiException {
    private static final long serialVersionUID = 1L;

    public RateLimitException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
