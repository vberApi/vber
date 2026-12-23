package ai.vber.sdk.errors;

/** Base class of every exception thrown by this SDK (unchecked). */
public class VberException extends RuntimeException {
    private static final long serialVersionUID = 1L;
    private String taskId;
    private String idempotencyKey;
    private boolean unreadable;

    public VberException(String message) {
        super(message);
    }

    public VberException(String message, Throwable cause) {
        super(message, cause);
    }

    VberException(String message, String taskId) {
        super(message);
        this.taskId = taskId;
    }

    /**
     * The task the call was waiting for: set on every exception that tasks().run and tasks().await
     * throw once the task exists, {@code null} on others. The task carries on: await it again instead
     * of creating another.
     */
    public final String taskId() { return taskId; }

    /** Called by the SDK. */
    public final void attachTaskId(String id) { this.taskId = id; }

    /**
     * The Idempotency-Key the failed request was sent under, on every exception of a POST; {@code null}
     * on others. Repeat the same call with this key and nothing runs or is charged twice.
     */
    public final String idempotencyKey() { return idempotencyKey; }

    /** Called by the SDK. */
    public final void attachIdempotencyKey(String key) { this.idempotencyKey = key; }

    /** Called by the SDK: a successful answer that cannot be read, or that ended early. The request ran. */
    public final void attachUnreadable(String key) {
        this.idempotencyKey = key;
        this.unreadable = true;
    }

    /** Whether the request may have run, or still be running, although it failed. */
    boolean outcomeUnknown() { return false; }

    /**
     * The message; it names the task when {@link #taskId()} is set, and the {@link #idempotencyKey()}
     * when its result is not known (no answer, one that cannot be read, or still running).
     */
    @Override
    public String getMessage() {
        String message = super.getMessage();
        if (idempotencyKey != null && (unreadable || outcomeUnknown())) {
            message += " (Idempotency-Key " + idempotencyKey + ")";
        }
        return taskId == null || (message != null && message.contains(taskId)) ? message : message + " (task " + taskId + ")";
    }
}
