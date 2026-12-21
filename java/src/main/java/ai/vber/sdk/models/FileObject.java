package ai.vber.sdk.models;

import java.util.Map;

/** An input file; url() is accepted by URL input parameters once status() is ready. */
public final class FileObject extends ApiObject {
    private String id;
    private String object;
    private String filename;
    private String contentType;
    private long size;
    private String status;
    private String url;
    private long createdAt;
    private long expiresAt;
    private Upload upload;

    public String id() { return id; }
    public String object() { return object; }
    public String filename() { return filename; }
    public String contentType() { return contentType; }
    public long size() { return size; }
    public String status() { return status; }
    public String url() { return url; }
    public long createdAt() { return createdAt; }
    public long expiresAt() { return expiresAt; }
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
