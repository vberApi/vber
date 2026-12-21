package ai.vber.sdk.params;

/** Filters of GET /v1/tasks. */
public final class TaskListParams extends Params<TaskListParams> {
    public TaskListParams limit(Integer value) {
        return put("limit", value);
    }

    public TaskListParams cursor(String value) {
        return put("cursor", value);
    }

    public TaskListParams status(String value) {
        return put("status", value);
    }

    public TaskListParams model(String value) {
        return put("model", value);
    }

    public TaskListParams createdAfter(Long value) {
        return put("created_after", value);
    }

    public TaskListParams createdBefore(Long value) {
        return put("created_before", value);
    }
}
