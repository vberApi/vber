package ai.vber.sdk.params;

import java.util.Map;

/** Body of POST /v1/tasks; input is validated against the model input_schema. */
public final class TaskCreateParams extends BillableParams<TaskCreateParams> {
    /** Required members. */
    public static TaskCreateParams of(String model, Map<String, Object> input) {
        return new TaskCreateParams().model(model).input(input);
    }

    public TaskCreateParams model(String value) {
        return put("model", value);
    }

    public TaskCreateParams input(Map<String, Object> value) {
        return put("input", value);
    }

    /** HTTPS endpoint receiving this task's events. */
    public TaskCreateParams webhookUrl(String value) {
        return put("webhook_url", value);
    }

    /** Up to 16 string pairs, returned unchanged. */
    public TaskCreateParams metadata(Map<String, String> value) {
        return put("metadata", value);
    }

    public TaskCreateParams user(String value) {
        return put("user", value);
    }
}
