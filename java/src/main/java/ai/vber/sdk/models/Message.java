package ai.vber.sdk.models;

import java.util.List;
import java.util.Map;

/** An Anthropic Messages-compatible response. */
public final class Message extends ApiObject {
    private String id;
    private String type;
    private String role;
    private String model;
    private List<Map<String, Object>> content;
    private String stopReason;
    private String stopSequence;
    private Map<String, Object> usage;

    public String id() { return id; }
    public String type() { return type; }
    public String role() { return role; }
    public String model() { return model; }
    public List<Map<String, Object>> content() { return content; }
    public String stopReason() { return stopReason; }
    public String stopSequence() { return stopSequence; }
    public Map<String, Object> usage() { return usage; }

/** The text blocks joined. */
public String text() {
    StringBuilder b = new StringBuilder();
    if (content != null) {
        for (Map<String, Object> block : content) {
            if ("text".equals(block.get("type")) && block.get("text") != null) {
                b.append(block.get("text"));
            }
        }
    }
    return b.toString();
}
}
