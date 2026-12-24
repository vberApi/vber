package ai.vber.sdk.errors;

import ai.vber.sdk.models.OutputFile;
import ai.vber.sdk.models.SavedFile;
import java.util.List;
import java.util.Map;
import java.util.stream.Collectors;

/**
 * tasks().downloadAll could not save every file of a task. The others are complete on disk
 * ({@link #saved()}); {@link #failed()} holds each missing file with its exception. Call it again to
 * fetch only those.
 */
public class DownloadException extends VberException {
    private static final long serialVersionUID = 1L;
    private final transient List<SavedFile> saved;
    private final transient Map<OutputFile, VberException> failed;

    /** Called by the SDK. */
    public DownloadException(String taskId, List<SavedFile> saved, Map<OutputFile, VberException> failed) {
        super(failed.size() + " of " + (saved.size() + failed.size()) + " files of task " + taskId + " were not saved ("
                + failed.entrySet().stream().limit(3).map(e -> e.getKey().filename() + ": " + e.getValue().getMessage()).collect(Collectors.joining("; "))
                + (failed.size() > 3 ? "; and " + (failed.size() - 3) + " more" : "") + "); call again to fetch only what is missing", taskId);
        initCause(failed.values().iterator().next());
        this.saved = saved;
        this.failed = failed;
    }

    public List<SavedFile> saved() { return saved; }
    public Map<OutputFile, VberException> failed() { return failed; }
}
