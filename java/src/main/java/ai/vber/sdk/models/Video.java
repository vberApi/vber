package ai.vber.sdk.models;

/** A task of a video model in the OpenAI Videos shape. */
public final class Video extends ApiObject {
    private String id;
    private String object;
    private String model;
    private String status;
    private int progress;
    private long createdAt;
    private Long completedAt;
    private long expiresAt;
    private String prompt;
    private String seconds;
    private String size;
    private TaskError error;
    private String cost;
    private String costEstimate;
    private String currency;

    public String id() { return id; }
    public String object() { return object; }
    public String model() { return model; }
    public String status() { return status; }
    public int progress() { return progress; }
    public long createdAt() { return createdAt; }
    public Long completedAt() { return completedAt; }
    public long expiresAt() { return expiresAt; }
    public String prompt() { return prompt; }
    public String seconds() { return seconds; }
    public String size() { return size; }
    public TaskError error() { return error; }
    public String cost() { return cost; }
    public String costEstimate() { return costEstimate; }
    public String currency() { return currency; }
}
