package ai.vber.sdk.models;

import java.util.List;

/** One page of tasks. */
public final class TaskList extends ApiObject {
    private String object;
    private List<Task> data;
    private String nextCursor;

    public String object() { return object; }
    public List<Task> data() { return data; }
    public String nextCursor() { return nextCursor; }
}
