package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 422 input_unprocessable: an input file could not be used. */
public class InputUnprocessableException extends UnprocessableEntityException {
    private static final long serialVersionUID = 1L;

    public InputUnprocessableException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
