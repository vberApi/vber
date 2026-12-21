package ai.vber.sdk.models;

import java.util.List;

/** The catalogue. */
public final class ModelList extends ApiObject {
    private String object;
    private List<Model> data;

    public String object() { return object; }
    public List<Model> data() { return data; }
}
