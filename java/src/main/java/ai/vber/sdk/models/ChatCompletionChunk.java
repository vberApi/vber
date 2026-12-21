package ai.vber.sdk.models;

import java.util.List;

/** One SSE payload of a streamed completion; usage() is set on the final chunk only. */
public final class ChatCompletionChunk extends ApiObject {
    private String id;
    private String object;
    private long created;
    private String model;
    private List<ChunkChoice> choices;
    private ChatUsage usage;

    public String id() { return id; }
    public String object() { return object; }
    public long created() { return created; }
    public String model() { return model; }
    public List<ChunkChoice> choices() { return choices; }
    public ChatUsage usage() { return usage; }

    /** One choice delta. */
    public static final class ChunkChoice extends ApiObject {
        private int index;
        private Delta delta;
        private String finishReason;

        public int index() { return index; }
        public Delta delta() { return delta; }
        public String finishReason() { return finishReason; }
    }

    /** The incremental content. */
    public static final class Delta extends ApiObject {
        private String role;
        private String content;
        private String reasoningContent;
        private String refusal;
        private List<DeltaToolCall> toolCalls;

        public String role() { return role; }
        public String content() { return content; }
        public String reasoningContent() { return reasoningContent; }
        public String refusal() { return refusal; }
        public List<DeltaToolCall> toolCalls() { return toolCalls; }
    }

    /** An incremental tool call. */
    public static final class DeltaToolCall extends ApiObject {
        private int index;
        private String id;
        private String type;
        private ChatToolCall.Function function;

        public int index() { return index; }
        public String id() { return id; }
        public String type() { return type; }
        public ChatToolCall.Function function() { return function; }
    }
}
