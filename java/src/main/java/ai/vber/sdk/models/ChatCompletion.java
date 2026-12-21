package ai.vber.sdk.models;

import java.util.List;

/** A synchronous chat completion; the charge is usage().cost(). */
public final class ChatCompletion extends ApiObject {
    private String id;
    private String object;
    private long created;
    private String model;
    private List<Choice> choices;
    private ChatUsage usage;
    private String systemFingerprint;

    public String id() { return id; }
    public String object() { return object; }
    public long created() { return created; }
    public String model() { return model; }
    public List<Choice> choices() { return choices; }
    public ChatUsage usage() { return usage; }
    public String systemFingerprint() { return systemFingerprint; }

/** Text of the first choice ("" when it only carries tool calls). */
public String text() {
    if (choices == null || choices.isEmpty() || choices.get(0).message() == null) {
        return "";
    }
    String c = choices.get(0).message().content();
    return c == null ? "" : c;
}

    /** One choice. */
    public static final class Choice extends ApiObject {
        private int index;
        private ChatCompletionMessage message;
        private String finishReason;

        public int index() { return index; }
        public ChatCompletionMessage message() { return message; }
        public String finishReason() { return finishReason; }
    }
}
