package ai.vber.sdk.params;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/** Body of a chat completion (stream is set by the method). */
public final class ChatCompletionParams extends BillableParams<ChatCompletionParams> {
    /** Required members. */
    public static ChatCompletionParams of(String model) {
        return new ChatCompletionParams().model(model);
    }

    public ChatCompletionParams model(String value) {
        return put("model", value);
    }

    /** Messages as maps: role, content, … */
    public ChatCompletionParams messages(List<Map<String, Object>> value) {
        return put("messages", value);
    }

    public ChatCompletionParams maxTokens(Integer value) {
        return put("max_tokens", value);
    }

    public ChatCompletionParams maxCompletionTokens(Integer value) {
        return put("max_completion_tokens", value);
    }

    public ChatCompletionParams temperature(Double value) {
        return put("temperature", value);
    }

    public ChatCompletionParams topP(Double value) {
        return put("top_p", value);
    }

    public ChatCompletionParams presencePenalty(Double value) {
        return put("presence_penalty", value);
    }

    public ChatCompletionParams frequencyPenalty(Double value) {
        return put("frequency_penalty", value);
    }

    public ChatCompletionParams stop(List<String> value) {
        return put("stop", value);
    }

    public ChatCompletionParams seed(Long value) {
        return put("seed", value);
    }

    public ChatCompletionParams tools(List<Map<String, Object>> value) {
        return put("tools", value);
    }

    public ChatCompletionParams toolChoice(Object value) {
        return put("tool_choice", value);
    }

    public ChatCompletionParams parallelToolCalls(Boolean value) {
        return put("parallel_tool_calls", value);
    }

    public ChatCompletionParams responseFormat(Map<String, Object> value) {
        return put("response_format", value);
    }

    public ChatCompletionParams reasoningEffort(String value) {
        return put("reasoning_effort", value);
    }

    /** Stable identifier of your end user. */
    public ChatCompletionParams user(String value) {
        return put("user", value);
    }

    /** Appends a message with text content. */
    @SuppressWarnings("unchecked")
    public ChatCompletionParams message(String role, String content) {
        List<Map<String, Object>> list = (List<Map<String, Object>>) body.computeIfAbsent("messages", k -> new ArrayList<Map<String, Object>>());
        Map<String, Object> m = new LinkedHashMap<>();
        m.put("role", role);
        m.put("content", content);
        list.add(m);
        return this;
    }
}
