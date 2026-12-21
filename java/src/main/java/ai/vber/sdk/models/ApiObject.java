package ai.vber.sdk.models;

import com.fasterxml.jackson.annotation.JsonAnySetter;
import com.fasterxml.jackson.annotation.JsonIgnore;
import ai.vber.sdk.ResponseMeta;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Base of every response model. Fields this SDK version does not model stay readable through
 * {@link #extra()} / {@link #get(String)}, so a newer API never breaks an older SDK. {@link #meta()}
 * holds the request id, X-Cost and rate-limit facts of the response.
 */
public abstract class ApiObject {
    @JsonIgnore
    private transient ResponseMeta meta;
    @JsonIgnore
    private final Map<String, Object> extra = new LinkedHashMap<>();

    @JsonAnySetter
    void putExtra(String key, Object value) {
        extra.put(key, value);
    }

    /** Transport facts of the response this object came from ({@code null} for nested objects). */
    public ResponseMeta meta() {
        return meta;
    }

    /** Fields not modelled by this SDK version. */
    public Map<String, Object> extra() {
        return Collections.unmodifiableMap(extra);
    }

    /** A field not modelled by this SDK version, or {@code null}. */
    public Object get(String name) {
        return extra.get(name);
    }

    /** Internal: attaches the response facts. */
    public void attachMeta(ResponseMeta meta) {
        this.meta = meta;
    }
}
