package ai.vber.sdk.models;

import java.util.List;
import java.util.Map;

/**
 * A file: a one-off input, or a file of the asset library. Its id() and url() are accepted by URL
 * input parameters once status() is ready.
 */
public final class FileObject extends ApiObject {
    private String id;
    private String object;
    private String filename;
    private String contentType;
    private long size;
    private String status;
    private String url;
    private long createdAt;
    private Long expiresAt;
    private String purpose;
    private String folder;
    private List<String> tags;
    private String sha256;
    private FileMedia media;
    private Upload upload;

    public String id() { return id; }
    public String object() { return object; }
    public String filename() { return filename; }
    public String contentType() { return contentType; }
    public long size() { return size; }
    public String status() { return status; }
    public String url() { return url; }
    public long createdAt() { return createdAt; }
    /** Time the file is deleted (Unix seconds); {@code null} for a library file, which is kept until it is deleted. */
    public Long expiresAt() { return expiresAt; }
    /** input or library; {@code null} when the API did not state it. */
    public String purpose() { return purpose; }
    /** Library files only: the folder path; "" is the top level. */
    public String folder() { return folder; }
    /** Library files only. */
    public List<String> tags() { return tags; }
    /** Library files only: hex SHA-256 of the content. */
    public String sha256() { return sha256; }
    /** What was measured from the content once the file was ready, or {@code null}. */
    public FileMedia media() { return media; }
    /**
     * Direct-upload instructions (create response only); {@code null} when the library already holds
     * the same bytes: there is nothing to send.
     */
    public Upload upload() { return upload; }

    /** Direct-upload instructions (create response only). */
    public static final class Upload extends ApiObject {
        private String url;
        private String method;
        private Map<String, String> headers;
        private long expiresAt;

        public String url() { return url; }
        public String method() { return method; }
        public Map<String, String> headers() { return headers; }
        public long expiresAt() { return expiresAt; }
    }
}
