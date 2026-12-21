package ai.vber.sdk.params;

/** Body of an image generation. */
public final class ImageGenerateParams extends BillableParams<ImageGenerateParams> {
    /** Required members. */
    public static ImageGenerateParams of(String model, String prompt) {
        return new ImageGenerateParams().model(model).prompt(prompt);
    }

    public ImageGenerateParams model(String value) {
        return put("model", value);
    }

    public ImageGenerateParams prompt(String value) {
        return put("prompt", value);
    }

    public ImageGenerateParams n(Integer value) {
        return put("n", value);
    }

    public ImageGenerateParams size(String value) {
        return put("size", value);
    }

    public ImageGenerateParams responseFormat(String value) {
        return put("response_format", value);
    }

    public ImageGenerateParams user(String value) {
        return put("user", value);
    }
}
