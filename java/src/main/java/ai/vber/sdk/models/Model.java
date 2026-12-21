package ai.vber.sdk.models;

import java.util.List;

/** A catalogue entry. */
public final class Model extends ApiObject {
    private String id;
    private String object;
    private String displayName;
    private String vendor;
    private String modality;
    private List<String> taskTypes;
    private String mode;
    private String endpoint;
    private String status;
    private List<String> tags;
    private String description;
    private ModelPricing pricing;
    private long createdAt;

    public String id() { return id; }
    public String object() { return object; }
    public String displayName() { return displayName; }
    public String vendor() { return vendor; }
    public String modality() { return modality; }
    public List<String> taskTypes() { return taskTypes; }
    public String mode() { return mode; }
    public String endpoint() { return endpoint; }
    public String status() { return status; }
    public List<String> tags() { return tags; }
    public String description() { return description; }
    public ModelPricing pricing() { return pricing; }
    public long createdAt() { return createdAt; }
}
