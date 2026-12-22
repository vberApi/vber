package ai.vber.sdk.errors;

/** No complete response within the configured timeout (for streams and downloads: no headers). */
public class ApiTimeoutException extends ConnectionException {
    private static final long serialVersionUID = 1L;

    public ApiTimeoutException(String message) {
        super(message);
    }

    public ApiTimeoutException(String message, Throwable cause) {
        super(message, cause);
    }
}
