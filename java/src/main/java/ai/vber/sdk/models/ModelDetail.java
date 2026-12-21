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
    private List<String> tags;
    private String description;
    private ModelPricing pricing;
    private long createdAt;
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
    public List<String> tags() { return tags; }
    public String description() { return description; }
    public ModelPricing pricing() { return pricing; }
    public long createdAt() { return createdAt; }
    public Map<String, Object> inputSchema() { return inputSchema; }
    public Map<String, Object> outputSchema() { return outputSchema; }
    public List<Map<String, Object>> examples() { return examples; }
}
