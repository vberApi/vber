package ai.vber.sdk.models;

import java.util.List;

/** The assistant message of a choice. */
public final class ChatCompletionMessage extends ApiObject {
    private String role;
    private String content;
    private String reasoningContent;
    private String refusal;
    private List<ChatToolCall> toolCalls;

    public String role() { return role; }
    public String content() { return content; }
    public String reasoningContent() { return reasoningContent; }
    public String refusal() { return refusal; }
    public List<ChatToolCall> toolCalls() { return toolCalls; }
}
