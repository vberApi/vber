package ai.vber.sdk.models;

import java.util.Map;

/** A verified webhook delivery; data() is the task snapshot for task.* events. */
public final class WebhookEvent extends ApiObject {
    private String id;
    private String object;
    private String type;
    private long createdAt;
    private Map<String, Object> data;

    public String id() { return id; }
    public String object() { return object; }
    public String type() { return type; }
    public long createdAt() { return createdAt; }
    public Map<String, Object> data() { return data; }
}
