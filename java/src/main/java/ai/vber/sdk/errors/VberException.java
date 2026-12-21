package ai.vber.sdk.errors;

/** Base class of every exception thrown by this SDK (unchecked). */
public class VberException extends RuntimeException {
    private static final long serialVersionUID = 1L;

    public VberException(String message) {
        super(message);
    }

    public VberException(String message, Throwable cause) {
        super(message, cause);
    }
}
