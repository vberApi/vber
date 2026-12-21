package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 503 service_unavailable: retry after retryAfter(). */
public class ServiceUnavailableException extends ServerException {
    private static final long serialVersionUID = 1L;

    public ServiceUnavailableException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
