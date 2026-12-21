package ai.vber.sdk.models;

import java.util.List;
import java.util.Map;

/** Embedding vectors and the charge (usage().get("cost")). */
public final class EmbeddingsResponse extends ApiObject {
    private String object;
    private List<Embedding> data;
    private String model;
    private Map<String, Object> usage;

    public String object() { return object; }
    public List<Embedding> data() { return data; }
    public String model() { return model; }
    public Map<String, Object> usage() { return usage; }

    /** One vector: a list of numbers, or a base64 string for encoding_format base64. */
    public static final class Embedding extends ApiObject {
        private String object;
        private int index;
        private Object embedding;

        public String object() { return object; }
        public int index() { return index; }
        public Object embedding() { return embedding; }
    }
}
