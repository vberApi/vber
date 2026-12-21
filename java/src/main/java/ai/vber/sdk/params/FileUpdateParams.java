package ai.vber.sdk.params;

import java.util.List;

/** Body of PATCH /v1/files/{id}; only the members set are sent. */
public final class FileUpdateParams extends Params<FileUpdateParams> {
    public FileUpdateParams filename(String value) {
        return put("filename", value);
    }

    /** The new folder path; "" moves the file to the top level. */
    public FileUpdateParams folder(String value) {
        return put("folder", value);
    }

    /** Replaces the tags of the file; an empty list clears them. */
    public FileUpdateParams tags(List<String> value) {
        return put("tags", value);
    }
}
