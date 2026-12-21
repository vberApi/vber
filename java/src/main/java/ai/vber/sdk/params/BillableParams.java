package ai.vber.sdk.params;

/**
 * Base of the parameters of a billable call: every one of them takes {@link #maxCost(String)}.
 *
 * @param <T> the concrete builder
 */
public abstract class BillableParams<T extends BillableParams<T>> extends Params<T> {
    /**
     * Caps the charge of this call, in USD as a decimal string with at most 4 places, e.g.
     * {@code "0.5000"}. A request whose conservative estimate is above it fails with
     * {@link ai.vber.sdk.errors.MaxCostExceededException} before any work; a stream stops where
     * the next output would pass it; the charge never exceeds it. {@code null} removes the cap.
     */
    public final T maxCost(String usd) {
        return put("max_cost", usd);
    }
}
