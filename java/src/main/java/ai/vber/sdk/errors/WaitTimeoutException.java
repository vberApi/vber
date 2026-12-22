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
        super(task.status() == null ? "no state of task " + task.id() + " was received within the wait timeout"
                : "task " + task.id() + " is still "
                + ("queued".equals(task.status()) && task.queuePosition() != null ? "queued (position " + task.queuePosition() + ")" : task.status())
                + " after the wait timeout", task.id());
        this.task = task;
    }

    /** The last state seen; only its id is set when no poll was answered. */
    public Task task() { return task; }
}
