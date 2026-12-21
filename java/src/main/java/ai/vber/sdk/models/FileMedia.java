package ai.vber.sdk.models;

/** What was measured from a file's content; a member that does not apply to the media type is {@code null}. */
public final class FileMedia extends ApiObject {
    private Integer width;
    private Integer height;
    private Double durationSeconds;
    private Double fps;

    public Integer width() { return width; }
    public Integer height() { return height; }
    public Double durationSeconds() { return durationSeconds; }
    public Double fps() { return fps; }
}
