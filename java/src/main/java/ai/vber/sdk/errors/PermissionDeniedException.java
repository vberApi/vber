package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 403 permission_error: account suspended, IP not allowed, key scope insufficient. */
public class PermissionDeniedException extends ApiException {
    private static final long serialVersionUID = 1L;

    public PermissionDeniedException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
