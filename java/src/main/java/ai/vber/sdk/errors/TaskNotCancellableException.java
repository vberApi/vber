package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/**
 * 409 task_not_cancellable: the task has started (processing) or finished and can no longer be
 * canceled; it is not affected. Only a queued task can be canceled. Never retried.
 */
public class TaskNotCancellableException extends ConflictException {
    private static final long serialVersionUID = 1L;

    public TaskNotCancellableException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
