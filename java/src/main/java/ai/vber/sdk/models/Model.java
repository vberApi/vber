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
    private Long retiresAt;
    private String replacement;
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
    /**
     * Unix time (seconds) a {@code deprecated} model stops working: from then on it leaves the list
     * and calls to it fail with {@code model_retired} (for 90 days, then {@code model_not_found}).
     * {@code null} when no end time is set.
     */
    public Long retiresAt() { return retiresAt; }
    /** ID of the model to move to; {@code null} when none is named. */
    public String replacement() { return replacement; }
    public List<String> tags() { return tags; }
    public String description() { return description; }
    public ModelPricing pricing() { return pricing; }
    public long createdAt() { return createdAt; }
}
