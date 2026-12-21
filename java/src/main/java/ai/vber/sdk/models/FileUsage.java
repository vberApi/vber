package ai.vber.sdk.models;

import java.util.List;

/**
 * What the asset library holds against what it may hold, and whether the account has opened its
 * library: files can be added only to an open one (files().enable()).
 */
public final class FileUsage extends ApiObject {
    private String object;
    private long bytesUsed;
    private long bytesLimit;
    private long files;
    private boolean enabled;
    private Long enabledAt;
    private String minPaid;
    private String paid;
    private boolean eligible;
    private List<Folder> folders;

    public String object() { return object; }
    /** Total size of the library, uploads that are still pending included. */
    public long bytesUsed() { return bytesUsed; }
    /** What the library may hold. */
    public long bytesLimit() { return bytesLimit; }
    public long files() { return files; }
    /** Whether the account has opened its asset library. */
    public boolean enabled() { return enabled; }
    /** Time the library was opened (Unix seconds); null while it is not open. */
    public Long enabledAt() { return enabledAt; }
    /** Total the account must have paid before it can open its library, as a decimal string; "0.0000" = no condition. */
    public String minPaid() { return minPaid; }
    /** What the account has paid so far, as a decimal string. */
    public String paid() { return paid; }
    /** Whether paid() has reached minPaid(); an open library takes no new files while it has not. */
    public boolean eligible() { return eligible; }
    /** Every folder that holds a file, with what it holds directly. */
    public List<Folder> folders() { return folders; }

    /** One folder of the library; path() "" is the top level. */
    public static final class Folder extends ApiObject {
        private String path;
        private long files;
        private long bytes;

        public String path() { return path; }
        public long files() { return files; }
        public long bytes() { return bytes; }
    }
}
