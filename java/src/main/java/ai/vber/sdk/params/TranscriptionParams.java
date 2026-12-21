package ai.vber.sdk.params;

import ai.vber.sdk.FileInput;

/** A multipart transcription request. */
public final class TranscriptionParams extends BillableParams<TranscriptionParams> {
    /** Required members. */
    public static TranscriptionParams of(String model, FileInput file) {
        return new TranscriptionParams().model(model).file(file);
    }

    public TranscriptionParams model(String value) {
        return put("model", value);
    }

    public TranscriptionParams file(FileInput value) {
        return put("file", value);
    }

    public TranscriptionParams language(String value) {
        return put("language", value);
    }

    public TranscriptionParams prompt(String value) {
        return put("prompt", value);
    }

    /** json or verbose_json here; text formats through createText. */
    public TranscriptionParams responseFormat(String value) {
        return put("response_format", value);
    }

    public TranscriptionParams temperature(Double value) {
        return put("temperature", value);
    }

    public TranscriptionParams user(String value) {
        return put("user", value);
    }
}
