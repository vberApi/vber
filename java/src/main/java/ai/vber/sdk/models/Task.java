package ai.vber.sdk.models;

import java.util.List;
import java.util.Map;
import java.util.stream.Collectors;

/**
 * A unified asynchronous task. cost() is set once the task is terminal; costEstimate(), the
 * conservative estimate it was quoted (not a cap), stays beside it so the two can be compared, and
 * maxCostEstimate() is the limit on the estimate it was created under (null when none was set): cost()
 * follows the actual usage and can be above it. While queued (waiting for a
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
    private String maxCostEstimate;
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
    public String maxCostEstimate() { return maxCostEstimate; }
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

/**
 * Every result file of output, each once, with what it is and the filename to save it under: the main
 * artefact first. The links stop working at expiresAt at the latest; for an account whose links are
 * signed, retrieving the task again gives fresh ones.
 */
public List<OutputFile> outputFiles() { return OutputFile.of(output); }

/** The URL of every file of {@link #outputFiles()}, in the same order. */
public List<String> outputUrls() {
    return outputFiles().stream().map(OutputFile::url).collect(Collectors.toUnmodifiableList());
}
}
