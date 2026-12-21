package ai.vber.sdk.params;

import java.util.Map;

/** The OpenAI Videos request. */
public final class VideoCreateParams extends BillableParams<VideoCreateParams> {
    /** Required members. */
    public static VideoCreateParams of(String model) {
        return new VideoCreateParams().model(model);
    }

    public VideoCreateParams model(String value) {
        return put("model", value);
    }

    public VideoCreateParams prompt(String value) {
        return put("prompt", value);
    }

    public VideoCreateParams seconds(String value) {
        return put("seconds", value);
    }

    public VideoCreateParams size(String value) {
        return put("size", value);
    }

    /** A URL, a reference map (file_id or image_url) or a FileInput (multipart). */
    public VideoCreateParams inputReference(Object value) {
        return put("input_reference", value);
    }

    public VideoCreateParams webhookUrl(String value) {
        return put("webhook_url", value);
    }

    public VideoCreateParams metadata(Map<String, String> value) {
        return put("metadata", value);
    }

    public VideoCreateParams user(String value) {
        return put("user", value);
    }
}
