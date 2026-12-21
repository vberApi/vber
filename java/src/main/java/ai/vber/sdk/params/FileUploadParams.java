package ai.vber.sdk.params;

import java.util.List;

/** Library options of files().upload; nothing set uploads a one-off input. */
public final class FileUploadParams extends Params<FileUploadParams> {
    /** Keeps the file in the asset library until it is deleted. */
    public static FileUploadParams library() {
        return new FileUploadParams().purpose("library");
    }

    /** "library" keeps the file in the asset library until it is deleted; not set, it is a one-off input that expires. */
    public FileUploadParams purpose(String value) {
        return put("purpose", value);
    }

    /** Library only: folder path, segments separated by "/". */
    public FileUploadParams folder(String value) {
        return put("folder", value);
    }

    /** Library only. */
    public FileUploadParams tags(List<String> value) {
        return put("tags", value);
    }
}
