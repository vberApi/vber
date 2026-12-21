package ai.vber.sdk.params;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** An Anthropic Messages request. */
public final class MessageParams extends BillableParams<MessageParams> {
    /** Required members. */
    public static MessageParams of(String model, Integer maxTokens) {
        return new MessageParams().model(model).maxTokens(maxTokens);
    }

    public MessageParams model(String value) {
        return put("model", value);
    }

    public MessageParams maxTokens(Integer value) {
        return put("max_tokens", value);
    }

    public MessageParams messages(List<Map<String, Object>> value) {
        return put("messages", value);
    }

    public MessageParams system(Object value) {
        return put("system", value);
    }

    public MessageParams temperature(Double value) {
        return put("temperature", value);
    }

    public MessageParams topP(Double value) {
        return put("top_p", value);
    }

    public MessageParams topK(Integer value) {
        return put("top_k", value);
    }

    public MessageParams stopSequences(List<String> value) {
        return put("stop_sequences", value);
    }

    public MessageParams tools(List<Map<String, Object>> value) {
        return put("tools", value);
    }

    public MessageParams toolChoice(Map<String, Object> value) {
        return put("tool_choice", value);
    }

    /** Appends a message with text content. */
    @SuppressWarnings("unchecked")
    public MessageParams message(String role, String content) {
        List<Map<String, Object>> list = (List<Map<String, Object>>) body.computeIfAbsent("messages", k -> new ArrayList<Map<String, Object>>());
        Map<String, Object> m = new LinkedHashMap<>();
        m.put("role", role);
        m.put("content", content);
        list.add(m);
        return this;
    }
}
