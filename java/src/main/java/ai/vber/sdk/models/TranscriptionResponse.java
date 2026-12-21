package ai.vber.sdk.models;

import java.util.List;
import java.util.Map;

/** A JSON transcription and its charge. */
public final class TranscriptionResponse extends ApiObject {
    private String text;
    private String language;
    private Double duration;
    private List<Map<String, Object>> segments;
    private Map<String, Object> usage;
    private String cost;
    private String currency;

    public String text() { return text; }
    public String language() { return language; }
    public Double duration() { return duration; }
    public List<Map<String, Object>> segments() { return segments; }
    public Map<String, Object> usage() { return usage; }
    public String cost() { return cost; }
    public String currency() { return currency; }
}
