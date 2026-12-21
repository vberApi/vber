package ai.vber.sdk.models;

/** One event of a Messages or Responses stream; read its fields with get(name). */
public final class StreamEvent extends ApiObject {
    private String type;

    public String type() { return type; }
}
