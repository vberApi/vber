package ai.vber.sdk.models;

import java.util.List;
import java.util.Map;

/** A model with its input and output JSON Schemas and examples. */
public final class ModelDetail extends ApiObject {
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
    private List<String> chatInputs;
    private Map<String, Object> inputSchema;
    private Map<String, Object> outputSchema;
    private List<Map<String, Object>> examples;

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
    /**
     * The kinds of file a chat model reads in its messages beside text: image, audio, video, document;
     * {@code null} for any other model.
     */
    public List<String> chatInputs() { return chatInputs; }
    public Map<String, Object> inputSchema() { return inputSchema; }
    public Map<String, Object> outputSchema() { return outputSchema; }
    public List<Map<String, Object>> examples() { return examples; }
}
