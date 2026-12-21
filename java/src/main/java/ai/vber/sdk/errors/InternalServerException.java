package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 500 internal_error. */
public class InternalServerException extends ServerException {
    private static final long serialVersionUID = 1L;

    public InternalServerException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
