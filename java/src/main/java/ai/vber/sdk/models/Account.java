package ai.vber.sdk.models;

import com.fasterxml.jackson.annotation.JsonProperty;

/** Balance, available amount, every concurrency pool with what is in use and queued, and the calling key's limits. */
public final class Account extends ApiObject {
    private String object;
    private String id;
    private String status;
    private String balance;
    private String available;
    private String currency;
    private Concurrency concurrency;
    private Limits limits;
    private Key key;

    public String object() { return object; }
    public String id() { return id; }
    public String status() { return status; }
    public String balance() { return balance; }
    public String available() { return available; }
    public String currency() { return currency; }
    public Concurrency concurrency() { return concurrency; }
    public Limits limits() { return limits; }
    public Key key() { return key; }

    /**
     * Concurrency limits by pool. A request to a model counts in the model's own pool when it is
     * listed in {@code models()}, otherwise in its category's pool.
     */
    public static final class Concurrency extends ApiObject {
        @JsonProperty("spend_28d")
        private String spend28d;
        private int windowDays;
        private Long downgradeAt;
        private java.util.List<Pool> categories;
        private java.util.List<Pool> models;

        public String spend28d() { return spend28d; }
        /** The spend window the tiers are measured over, in UTC days. */
        public int windowDays() { return windowDays; }
        /** When a pending tier downgrade takes effect (Unix seconds); {@code null} when none is pending. */
        public Long downgradeAt() { return downgradeAt; }
        /** One pool per category, always all five. */
        public java.util.List<Pool> categories() { return categories; }
        /** Models with a pool of their own. */
        public java.util.List<Pool> models() { return models; }
    }

    /**
     * One concurrency pool: a category's shared pool ({@code model()} is null) or a model's own pool.
     * {@code limit()} null means unlimited, 0 that the pool's models are not available.
     */
    public static final class Pool extends ApiObject {
        private String model;
        private String category;
        private Integer limit;
        private int inUse;
        private int queued;
        private NextTier nextTier;
        private Integer downgradeTo;

        /** The model of its own pool; {@code null} on a category pool. */
        public String model() { return model; }
        public String category() { return category; }
        public Integer limit() { return limit; }
        /** Synchronous requests in progress plus started, unfinished tasks. */
        public int inUse() { return inUse; }
        /** Tasks waiting for a free slot. */
        public int queued() { return queued; }
        /** {@code null} when the limit does not depend on spend or is at its top tier. */
        public NextTier nextTier() { return nextTier; }
        /** The limit once the pending downgrade takes effect; {@code null} when it does not change this pool. */
        public Integer downgradeTo() { return downgradeTo; }
    }

    /** The next tier of a pool's concurrency limit. */
    public static final class NextTier extends ApiObject {
        private String minSpend;
        private int concurrency;
        private String remaining;

        public String minSpend() { return minSpend; }
        public int concurrency() { return concurrency; }
        public String remaining() { return remaining; }
    }

    /** Account spend limits. */
    public static final class Limits extends ApiObject {
        private String monthlySpendLimit;
        private String monthSpend;

        public String monthlySpendLimit() { return monthlySpendLimit; }
        public String monthSpend() { return monthSpend; }
    }

    /** The calling API key. */
    public static final class Key extends ApiObject {
        private String id;
        private String name;
        private String kind;
        private java.util.List<String> scopes;
        private String dailyLimit;
        private String monthlyLimit;
        private String daySpend;
        private String monthSpend;
        private Integer concurrencyLimit;

        public String id() { return id; }
        public String name() { return name; }
        public String kind() { return kind; }
        public java.util.List<String> scopes() { return scopes; }
        public String dailyLimit() { return dailyLimit; }
        public String monthlyLimit() { return monthlyLimit; }
        public String daySpend() { return daySpend; }
        public String monthSpend() { return monthSpend; }
        public Integer concurrencyLimit() { return concurrencyLimit; }
    }
}
