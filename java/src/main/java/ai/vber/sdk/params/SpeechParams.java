package ai.vber.sdk.params;

/** Body of a speech synthesis. */
public final class SpeechParams extends BillableParams<SpeechParams> {
    /** Required members. */
    public static SpeechParams of(String model, String input, String voice) {
        return new SpeechParams().model(model).input(input).voice(voice);
    }

    public SpeechParams model(String value) {
        return put("model", value);
    }

    public SpeechParams input(String value) {
        return put("input", value);
    }

    public SpeechParams voice(String value) {
        return put("voice", value);
    }

    public SpeechParams responseFormat(String value) {
        return put("response_format", value);
    }

    public SpeechParams speed(Double value) {
        return put("speed", value);
    }

    public SpeechParams user(String value) {
        return put("user", value);
    }
}
