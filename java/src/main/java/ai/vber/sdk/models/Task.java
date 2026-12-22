package ai.vber.sdk.models;

import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Map;
import java.util.Set;

/**
 * A unified asynchronous task. cost() is set once the task is terminal; costEstimate(), the
 * conservative estimate it was quoted (not a cap), stays beside it so the two can be compared, and
 * maxCost() is the charge limit it runs under (null when none was set). While queued (waiting for a
 * free concurrency slot), queuePosition() is its place in its pool's queue (1 = next to start); null
 * in every other status.
 */
public final class Task extends ApiObject {
    private String id;
    private String object;
    private String model;
    /** queued, processing, succeeded, failed or canceled. */
    private String status;
    private Integer queuePosition;
    private int progress;
    /** Result once succeeded, shaped by the model output_schema; URLs point to the platform CDN. */
    private Map<String, Object> output;
    /** True once the result files are gone (retention ended at expiresAt, or deleted): output has no URLs. */
    private boolean outputExpired;
    private TaskError error;
    private String cost;
    private String costEstimate;
    private String maxCost;
    private String currency;
    private Map<String, Object> usage;
    private long createdAt;
    private Long queuedAt;
    private Long startedAt;
    private Long completedAt;
    private long expiresAt;
    private Map<String, String> metadata;

    public String id() { return id; }
    public String object() { return object; }
    public String model() { return model; }
    public String status() { return status; }
    /** Place in its pool's queue while queued (1 = next to start); {@code null} otherwise. */
    public Integer queuePosition() { return queuePosition; }
    public int progress() { return progress; }
    public Map<String, Object> output() { return output; }
    /** True once the result files are gone (retention ended at expiresAt, or deleted): output has no URLs. */
    public boolean outputExpired() { return outputExpired; }
    public TaskError error() { return error; }
    public String cost() { return cost; }
    public String costEstimate() { return costEstimate; }
    public String maxCost() { return maxCost; }
    public String currency() { return currency; }
    public Map<String, Object> usage() { return usage; }
    public long createdAt() { return createdAt; }
    /** When it began waiting in the queue; {@code null} when it started as soon as it was created. */
    public Long queuedAt() { return queuedAt; }
    /** When it left the queue and started; {@code null} while queued and if it never started. */
    public Long startedAt() { return startedAt; }
    public Long completedAt() { return completedAt; }
    public long expiresAt() { return expiresAt; }
    public Map<String, String> metadata() { return metadata; }

/** True for succeeded, failed and canceled. */
public boolean isTerminal() {
    return "succeeded".equals(status) || "failed".equals(status) || "canceled".equals(status);
}

/**
 * Only a queued task (it has not started) can be canceled. The status can change between a read and
 * a cancel, so the cancel's answer is the authority.
 */
public boolean isCancellable() {
    return "queued".equals(status);
}

/** Every result URL of output, each once: the main artefact first, previews (thumbnail, last frame) last. */
public List<String> outputUrls() {
    Set<String> out = new LinkedHashSet<>();
    walk(output, out);
    return Collections.unmodifiableList(new ArrayList<>(out));
}

private static void walk(Object v, Set<String> out) {
    if (v instanceof String) {
        String s = (String) v;
        String l = s.toLowerCase(java.util.Locale.ROOT);
        if (l.startsWith("https://") || l.startsWith("http://")) {
            out.add(s);
        }
    } else if (v instanceof List) {
        for (Object x : (List<?>) v) {
            walk(x, out);
        }
    } else if (v instanceof Map) {
        Map<?, ?> m = (Map<?, ?>) v;
        List<String> keys = new ArrayList<>();
        for (Object k : m.keySet()) {
            keys.add(String.valueOf(k));
        }
        keys.sort((a, b) -> {
            int ra = a.matches(".*(thumbnail|last_frame|preview|cover).*") ? 1 : 0;
            int rb = b.matches(".*(thumbnail|last_frame|preview|cover).*") ? 1 : 0;
            return ra != rb ? Integer.compare(ra, rb) : a.compareTo(b);
        });
        for (String k : keys) {
            walk(m.get(k), out);
        }
    }
}
}
