package ai.vber.sdk.models;

import java.util.Map;

/** Token counts and the final charge. */
public final class ChatUsage extends ApiObject {
    private int promptTokens;
    private int completionTokens;
    private int totalTokens;
    private String cost;
    private String currency;
    private Map<String, Object> promptTokensDetails;
    private Map<String, Object> completionTokensDetails;

    public int promptTokens() { return promptTokens; }
    public int completionTokens() { return completionTokens; }
    public int totalTokens() { return totalTokens; }
    public String cost() { return cost; }
    public String currency() { return currency; }
    public Map<String, Object> promptTokensDetails() { return promptTokensDetails; }
    public Map<String, Object> completionTokensDetails() { return completionTokensDetails; }
}
