package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/**
 * 404 model_retired: the model was on sale under this ID and was retired within the last 90 days
 * (after that the ID answers model_not_found). Nothing ran and nothing was charged. Never retried.
 */
public class ModelRetiredException extends NotFoundException {
    private static final long serialVersionUID = 1L;

    public ModelRetiredException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }

    /** When the model was retired (Unix seconds); {@code null} when the answer did not say. */
    public Long retiredAt() {
        Object value = details() == null ? null : details().get("retired_at");
        return value instanceof Number ? Long.valueOf(((Number) value).longValue()) : null;
    }

    /** The model to use instead; {@code null} when none is named or it is no longer on sale. */
    public String replacement() {
        Object value = details() == null ? null : details().get("replacement");
        return value instanceof String ? (String) value : null;
    }
}
