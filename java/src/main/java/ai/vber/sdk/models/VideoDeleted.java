package ai.vber.sdk.models;

/** A deletion confirmation. */
public final class VideoDeleted extends ApiObject {
    private String id;
    private String object;
    private boolean deleted;

    public String id() { return id; }
    public String object() { return object; }
    public boolean deleted() { return deleted; }
}
