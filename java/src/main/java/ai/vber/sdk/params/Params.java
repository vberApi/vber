package ai.vber.sdk.params;

import java.util.LinkedHashMap;
import java.util.Map;

/**
 * Base of the request parameter builders: typed setters for the documented members, and
 * {@link #put(String, Object)} for any other member (e.g. model parameters of the model input_schema).
 *
 * @param <T> the concrete builder
 */
public abstract class Params<T extends Params<T>> {
    protected final Map<String, Object> body = new LinkedHashMap<>();

    @SuppressWarnings("unchecked")
    protected final T self() {
        return (T) this;
    }

    /** Sets any body member; {@code null} removes it. */
    public final T put(String name, Object value) {
        if (value == null) {
            body.remove(name);
        } else {
            body.put(name, value);
        }
        return self();
    }

    /** A copy of the body. */
    public final Map<String, Object> toMap() {
        return new LinkedHashMap<>(body);
    }
}
