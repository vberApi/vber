package ai.vber.sdk.models;

import java.util.Map;

/** One price line; price() is an exact decimal string (4 to 9 places). */
public final class PriceItem extends ApiObject {
    private String meter;
    private long per;
    private String price;
    private Map<String, Object> conditions;
    private String label;
    private PriceReference reference;

    public String meter() { return meter; }
    public long per() { return per; }
    public String price() { return price; }
    public Map<String, Object> conditions() { return conditions; }
    public String label() { return label; }
    /**
     * The same price in a unit people know, for display only (a token-billed video model: the
     * price of one second); {@code null} on most lines. The charge is always the meter quantity × price().
     */
    public PriceReference reference() { return reference; }
}
