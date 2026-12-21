package ai.vber.sdk.models;

import java.util.List;

/** One page of the asset library. */
public final class FileList extends ApiObject {
    private String object;
    private List<FileObject> data;
    private String nextCursor;

    public String object() { return object; }
    public List<FileObject> data() { return data; }
    public String nextCursor() { return nextCursor; }
}
