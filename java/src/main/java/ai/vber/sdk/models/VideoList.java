package ai.vber.sdk.models;

import java.util.List;

/** One page of videos. */
public final class VideoList extends ApiObject {
    private String object;
    private List<Video> data;
    private String firstId;
    private String lastId;
    private boolean hasMore;

    public String object() { return object; }
    public List<Video> data() { return data; }
    public String firstId() { return firstId; }
    public String lastId() { return lastId; }
    public boolean hasMore() { return hasMore; }
}
