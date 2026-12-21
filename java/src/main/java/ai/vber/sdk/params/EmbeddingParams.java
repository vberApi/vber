package ai.vber.sdk.params;

/** Body of an embeddings request. */
public final class EmbeddingParams extends BillableParams<EmbeddingParams> {
    /** Required members. */
    public static EmbeddingParams of(String model, Object input) {
        return new EmbeddingParams().model(model).input(input);
    }

    public EmbeddingParams model(String value) {
        return put("model", value);
    }

    /** A string or a list of strings. */
    public EmbeddingParams input(Object value) {
        return put("input", value);
    }

    public EmbeddingParams encodingFormat(String value) {
        return put("encoding_format", value);
    }

    public EmbeddingParams dimensions(Integer value) {
        return put("dimensions", value);
    }

    public EmbeddingParams user(String value) {
        return put("user", value);
    }
}
