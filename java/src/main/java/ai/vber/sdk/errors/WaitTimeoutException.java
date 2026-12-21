package ai.vber.sdk.errors;

import ai.vber.sdk.models.Task;

/**
 * tasks().await / run gave up before the task was terminal. The task carries on (running, or
 * waiting in its queue); {@code task()} is the last state seen. A queued task can still be canceled
 * free of charge.
 */
public class WaitTimeoutException extends VberException {
    private static final long serialVersionUID = 1L;
    private final transient Task task;

    public WaitTimeoutException(Task task) {
        super("task " + task.id() + " is still "
                + ("queued".equals(task.status()) && task.queuePosition() != null ? "queued (position " + task.queuePosition() + ")" : task.status())
                + " after the wait timeout");
        this.task = task;
    }

    /** The last state seen. */
    public Task task() { return task; }
}
