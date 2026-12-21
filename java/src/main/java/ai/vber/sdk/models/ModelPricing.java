package ai.vber.sdk.models;

import java.util.List;

/** A model's prices (the calling account's prices when authenticated). */
public final class ModelPricing extends ApiObject {
    private String currency;
    private String type;
    private PriceItem startingPrice;
    private List<PriceItem> items;
    private String minCharge;

    public String currency() { return currency; }
    public String type() { return type; }
    public PriceItem startingPrice() { return startingPrice; }
    public List<PriceItem> items() { return items; }
    public String minCharge() { return minCharge; }
}
