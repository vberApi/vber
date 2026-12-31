package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/** 402 billing_error: insufficient balance, spend limit reached, estimate above max_cost_estimate, account restricted. */
public class BillingException extends ApiException {
    private static final long serialVersionUID = 1L;

    public BillingException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
