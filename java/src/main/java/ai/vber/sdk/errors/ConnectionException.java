package ai.vber.sdk.errors;

/** The request produced no response (DNS, TLS, connection reset), or the connection was lost while its body was read. */
public class ConnectionException extends VberException {
    private static final long serialVersionUID = 1L;

    public ConnectionException(String message) {
        super(message);
    }

    public ConnectionException(String message, Throwable cause) {
        super(message, cause);
    }

    @Override
    boolean outcomeUnknown() { return true; }
}
