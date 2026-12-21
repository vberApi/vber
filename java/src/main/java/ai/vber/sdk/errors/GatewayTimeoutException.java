package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 504 timeout: the synchronous request timed out and was refunded. */
public class GatewayTimeoutException extends ServerException {
    private static final long serialVersionUID = 1L;

    public GatewayTimeoutException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
