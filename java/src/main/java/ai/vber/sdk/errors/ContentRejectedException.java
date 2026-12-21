package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 422 content_rejected: refused by content rules or the model safety policy. */
public class ContentRejectedException extends UnprocessableEntityException {
    private static final long serialVersionUID = 1L;

    public ContentRejectedException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
