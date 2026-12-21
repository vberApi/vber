package ai.vber.sdk.models;

import java.util.List;
import java.util.Map;

/** An OpenAI Responses-compatible response. */
public final class Response extends ApiObject {
    private String id;
    private String object;
    private long createdAt;
    private String status;
    private String model;
    private List<Map<String, Object>> output;
    private Map<String, Object> usage;
    private Map<String, Object> error;

    public String id() { return id; }
    public String object() { return object; }
    public long createdAt() { return createdAt; }
    public String status() { return status; }
    public String model() { return model; }
    public List<Map<String, Object>> output() { return output; }
    public Map<String, Object> usage() { return usage; }
    public Map<String, Object> error() { return error; }

/** The output_text parts of the message items joined. */
public String outputText() {
    StringBuilder b = new StringBuilder();
    if (output != null) {
        for (Map<String, Object> item : output) {
            if (!"message".equals(item.get("type")) || !(item.get("content") instanceof List)) {
                continue;
            }
            for (Object part : (List<?>) item.get("content")) {
                if (part instanceof Map && "output_text".equals(((Map<?, ?>) part).get("type"))) {
                    b.append(((Map<?, ?>) part).get("text"));
                }
            }
        }
    }
    return b.toString();
}
}
