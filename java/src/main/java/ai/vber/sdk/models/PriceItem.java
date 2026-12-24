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
    private String increment;
    private Long included;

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
    /**
     * The started unit the line is charged in: the quantity is rounded up to a multiple of it before
     * price() applies ({@code "1"}: every started second). {@code null}: the exact quantity.
     */
    public String increment() { return increment; }
    /**
     * How many units of the line every request gets without charge ({@code 1}: the first input image
     * is free); {@code null}: every unit is charged.
     */
    public Long included() { return included; }
}
