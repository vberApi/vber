package ai.vber.sdk.errors;

/** A webhook signature is missing, malformed, stale or does not match. */
public class WebhookVerificationException extends VberException {
    private static final long serialVersionUID = 1L;

    public WebhookVerificationException(String message) {
        super(message);
    }

    public WebhookVerificationException(String message, Throwable cause) {
        super(message, cause);
    }
}
