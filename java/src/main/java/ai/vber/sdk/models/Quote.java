package ai.vber.sdk.models;

/**
 * Returned by every quote() (dry_run). Nothing runs and nothing is charged.
 *
 * <p>{@link #costEstimate()} is a conservative estimate sized from the request, not a cap: the final
 * charge follows the actual usage ({@link #chargeBasis()} {@code "actual_usage"}), is usually lower,
 * and can be higher when the model used more than estimated, whether or not the call sets
 * max_cost_estimate ({@link #maxCostEstimate()}): that limit checks the estimate only.
 */
public final class Quote extends ApiObject {
    private String object;
    private String costEstimate;
    private String currency;
    private String chargeBasis;
    private String maxCostEstimate;

    public String object() { return object; }
    public String costEstimate() { return costEstimate; }
    public String currency() { return currency; }
    /** How the final charge is computed: {@code "actual_usage"}. */
    public String chargeBasis() { return chargeBasis; }
    /** The request's max_cost_estimate; {@code null} when none was set. */
    public String maxCostEstimate() { return maxCostEstimate; }
}
