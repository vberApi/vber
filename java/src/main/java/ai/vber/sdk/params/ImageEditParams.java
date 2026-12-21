package ai.vber.sdk.params;

/** An image edit: URL inputs go as JSON, FileInput inputs as multipart. */
public final class ImageEditParams extends BillableParams<ImageEditParams> {
    /** Required members. */
    public static ImageEditParams of(String model, String prompt) {
        return new ImageEditParams().model(model).prompt(prompt);
    }

    public ImageEditParams model(String value) {
        return put("model", value);
    }

    public ImageEditParams prompt(String value) {
        return put("prompt", value);
    }

    /** A URL, a list of URLs, a FileInput or a list of FileInputs. */
    public ImageEditParams image(Object value) {
        return put("image", value);
    }

    /** A URL or a FileInput. */
    public ImageEditParams mask(Object value) {
        return put("mask", value);
    }

    public ImageEditParams n(Integer value) {
        return put("n", value);
    }

    public ImageEditParams size(String value) {
        return put("size", value);
    }

    public ImageEditParams responseFormat(String value) {
        return put("response_format", value);
    }

    public ImageEditParams user(String value) {
        return put("user", value);
    }
}
