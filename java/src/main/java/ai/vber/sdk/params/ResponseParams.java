package ai.vber.sdk.params;

import java.util.List;
import java.util.Map;

/** An OpenAI Responses request (stateless). */
public final class ResponseParams extends BillableParams<ResponseParams> {
    /** Required members. */
    public static ResponseParams of(String model, Object input) {
        return new ResponseParams().model(model).input(input);
    }

    public ResponseParams model(String value) {
        return put("model", value);
    }

    /** A string or a list of input items. */
    public ResponseParams input(Object value) {
        return put("input", value);
    }

    public ResponseParams instructions(String value) {
        return put("instructions", value);
    }

    public ResponseParams maxOutputTokens(Integer value) {
        return put("max_output_tokens", value);
    }

    public ResponseParams temperature(Double value) {
        return put("temperature", value);
    }

    public ResponseParams topP(Double value) {
        return put("top_p", value);
    }

    public ResponseParams tools(List<Map<String, Object>> value) {
        return put("tools", value);
    }

    public ResponseParams toolChoice(Object value) {
        return put("tool_choice", value);
    }

    public ResponseParams text(Map<String, Object> value) {
        return put("text", value);
    }

    public ResponseParams reasoning(Map<String, Object> value) {
        return put("reasoning", value);
    }

    public ResponseParams user(String value) {
        return put("user", value);
    }
}
