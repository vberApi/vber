package ai.vber.sdk.params;

/**
 * Base of the parameters of a billable call: every one of them takes {@link #maxCostEstimate(String)}.
 *
 * @param <T> the concrete builder
 */
public abstract class BillableParams<T extends BillableParams<T>> extends Params<T> {
    /**
     * Limits the cost estimate of this call, in USD as a decimal string with at most 4 places, e.g.
     * {@code "0.5000"}. A request whose conservative estimate is above it fails with
     * {@link ai.vber.sdk.errors.MaxCostEstimateExceededException} before any work; a chat sent
     * without max_tokens has its output limit lowered to what the amount affords. It checks the estimate
     * only: the charge follows actual usage and can be above it. {@code null} removes the limit.
     */
    public final T maxCostEstimate(String usd) {
        return put("max_cost_estimate", usd);
    }
}
