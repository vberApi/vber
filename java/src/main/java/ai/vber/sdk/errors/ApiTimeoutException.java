package ai.vber.sdk.errors;

/** No response within the configured timeout. */
public class ApiTimeoutException extends ConnectionException {
    private static final long serialVersionUID = 1L;

    public ApiTimeoutException(String message) {
        super(message);
    }

    public ApiTimeoutException(String message, Throwable cause) {
        super(message, cause);
    }
}
