package ai.vber.sdk.errors;

/** An uploaded file failed validation (status rejected). */
public class FileRejectedException extends VberException {
    private static final long serialVersionUID = 1L;

    public FileRejectedException(String message) {
        super(message);
    }

    public FileRejectedException(String message, Throwable cause) {
        super(message, cause);
    }
}
