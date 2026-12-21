package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 5xx api_error. */
public class ServerException extends ApiException {
    private static final long serialVersionUID = 1L;

    public ServerException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
