package ai.vber.sdk.errors;

import ai.vber.sdk.models.Task;

/**
 * tasks().run ended failed or canceled; any charge is on {@code task().cost()}. {@code code()} is
 * the task's error code, e.g. queue_timeout for a task that never started (not charged).
 */
public class TaskFailedException extends VberException {
    private static final long serialVersionUID = 1L;
    private final transient Task task;

    public TaskFailedException(Task task) {
        super(task.error() != null
                ? "task " + task.id() + " " + task.status() + ": " + task.error().code() + ": " + task.error().message()
                : "task " + task.id() + " " + task.status(), task.id());
        this.task = task;
    }

    public Task task() { return task; }

    /** Code of the task error, or {@code null}. */
    public String code() { return task.error() == null ? null : task.error().code(); }
}
