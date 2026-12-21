package ai.vber.sdk.params;

import java.util.List;

/** Body of POST /v1/files. */
public final class FileCreateParams extends Params<FileCreateParams> {
    /** Required members. */
    public static FileCreateParams of(String filename, String contentType, long size) {
        return new FileCreateParams().filename(filename).contentType(contentType).size(size);
    }

    public FileCreateParams filename(String value) {
        return put("filename", value);
    }

    /** MIME type, e.g. image/png. */
    public FileCreateParams contentType(String value) {
        return put("content_type", value);
    }

    public FileCreateParams size(Long value) {
        return put("size", value);
    }

    /** Hex SHA-256 of the content, verified after the upload; required for the library. */
    public FileCreateParams sha256(String value) {
        return put("sha256", value);
    }

    /** "library" keeps the file in the asset library until it is deleted; "input" (default) is a one-off input that expires. */
    public FileCreateParams purpose(String value) {
        return put("purpose", value);
    }

    /** Library only: folder path, segments separated by "/". */
    public FileCreateParams folder(String value) {
        return put("folder", value);
    }

    /** Library only. */
    public FileCreateParams tags(List<String> value) {
        return put("tags", value);
    }
}
