package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Collections;
import java.util.Map;

/**
 * An error answered by the API: the fixed {@code type} / {@code code} vocabulary of the platform
 * error table, a message and the request id to quote to support.
 */
public class ApiException extends VberException {
    private static final long serialVersionUID = 1L;

    private final Integer status;
    private final String type;
    private final String code;
    private final String param;
    private final String requestId;
    private final Duration retryAfter;
    private final transient Map<String, Object> details;
    private final transient Map<String, String> headers;
    private final String body;

    public ApiException(String message, Integer status, String type, String code, String param, String requestId,
                        Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super((status != null ? status + " " : "") + (code != null ? code + ": " : "") + message
                + (requestId != null ? " (request " + requestId + ")" : ""));
        this.status = status;
        this.type = type;
        this.code = code;
        this.param = param;
        this.requestId = requestId;
        this.retryAfter = retryAfter;
        this.details = details;
        this.headers = headers == null ? Collections.emptyMap() : headers;
        this.body = body;
    }

    /** HTTP status; {@code null} for an error event inside a stream. */
    public Integer status() { return status; }
    public String type() { return type; }
    public String code() { return code; }
    /** Name of the offending parameter, when known. */
    public String param() { return param; }
    public String requestId() { return requestId; }
    /** Retry-After (429, 503); {@code null} when absent. */
    public Duration retryAfter() { return retryAfter; }
    /**
     * concurrency_limit_exceeded / queue_full: the refusing pool ({@code category}, {@code model},
     * {@code limit}, {@code in_use}, plus {@code queued} and {@code queue_limit}), or only {@code limit}
     * and {@code in_use} when the API key's own concurrency limit refused; spend_limit_exceeded:
     * {@code scope}, {@code spend_limit}, {@code remaining}, {@code resets_at}; model_retired:
     * {@code retired_at}, {@code replacement}.
     */
    public Map<String, Object> details() { return details; }
    /** Response headers, lower-case names. */
    public Map<String, String> headers() { return headers; }
    /** Raw response body. */
    public String body() { return body; }

    @Override
    boolean outcomeUnknown() { return "request_in_progress".equals(code); }
}
