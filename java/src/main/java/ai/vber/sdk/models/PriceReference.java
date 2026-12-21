package ai.vber.sdk.models;

/** A price restated per one unit of another meter, for display only; price() is approximate. */
public final class PriceReference extends ApiObject {
    private String meter;
    private String price;

    public String meter() { return meter; }
    public String price() { return price; }
}
