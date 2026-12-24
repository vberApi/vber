package ai.vber.sdk.params;

/** Filters of GET /v1/files (the asset library). */
public final class FileListParams extends Params<FileListParams> {
    public FileListParams limit(Integer value) {
        return put("limit", value);
    }

    public FileListParams cursor(String value) {
        return put("cursor", value);
    }

    /** Only the files in this folder; "" is the top level. Not set: every folder. */
    public FileListParams folder(String value) {
        return put("folder", value);
    }

    /** With folder, include the folders below it. */
    public FileListParams recursive(Boolean value) {
        return put("recursive", value);
    }

    /** image, video, audio, 3d or document. */
    public FileListParams type(String value) {
        return put("type", value);
    }

    public FileListParams tag(String value) {
        return put("tag", value);
    }

    /** Only files whose name contains this text. */
    public FileListParams q(String value) {
        return put("q", value);
    }
}
