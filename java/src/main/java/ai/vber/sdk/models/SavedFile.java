package ai.vber.sdk.models;

import java.nio.file.Path;

/** A result file on disk (tasks().downloadAll). */
public final class SavedFile {
    private final OutputFile file;
    private final Path path;
    private final long bytes;
    private final boolean skipped;

    public SavedFile(OutputFile file, Path path, long bytes, boolean skipped) {
        this.file = file;
        this.path = path;
        this.bytes = bytes;
        this.skipped = skipped;
    }

    public OutputFile file() { return file; }
    public Path path() { return path; }
    public long bytes() { return bytes; }
    /** It was there already, complete, from an earlier call: nothing was downloaded. */
    public boolean skipped() { return skipped; }
}
