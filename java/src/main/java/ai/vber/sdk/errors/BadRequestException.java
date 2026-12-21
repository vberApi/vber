package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 400 invalid_request_error: invalid, missing or unsupported parameter, invalid JSON. */
public class BadRequestException extends ApiException {
    private static final long serialVersionUID = 1L;

    public BadRequestException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
