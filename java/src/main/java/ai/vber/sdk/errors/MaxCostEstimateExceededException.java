package ai.vber.sdk.errors;

import java.time.Duration;
import java.util.Map;

/**
 * 402 max_cost_estimate_exceeded: the request's conservative estimate is above its max_cost_estimate. Nothing ran and
 * nothing was charged; raise max_cost_estimate or make the request smaller.
 */
public class MaxCostEstimateExceededException extends BillingException {
    private static final long serialVersionUID = 1L;

    public MaxCostEstimateExceededException(String message, Integer status, String type, String code, String param, String requestId,
            Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body) {
        super(message, status, type, code, param, requestId, retryAfter, details, headers, body);
    }
}
