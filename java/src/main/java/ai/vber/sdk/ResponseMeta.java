package ai.vber.sdk;

import java.util.Map;

/** Transport facts of a response, read from the platform headers. */
public final class ResponseMeta {
    private final int status;
    private final String requestId;
    private final String cost;
    private final Integer rateLimitLimit;
    private final Integer rateLimitRemaining;
    private final Integer rateLimitReset;
    private final String idempotencyKey;
    private final Map<String, String> headers;
    private final Integer concurrencyLimit;
    private final Integer concurrencyRemaining;

    public ResponseMeta(int status, String requestId, String cost, Integer rateLimitLimit, Integer rateLimitRemaining,
                        Integer rateLimitReset, String idempotencyKey, Map<String, String> headers) {
        this(status, requestId, cost, rateLimitLimit, rateLimitRemaining, rateLimitReset, idempotencyKey, headers, null, null);
    }

    public ResponseMeta(int status, String requestId, String cost, Integer rateLimitLimit, Integer rateLimitRemaining,
                        Integer rateLimitReset, String idempotencyKey, Map<String, String> headers,
                        Integer concurrencyLimit, Integer concurrencyRemaining) {
        this.status = status;
        this.requestId = requestId;
        this.cost = cost;
        this.rateLimitLimit = rateLimitLimit;
        this.rateLimitRemaining = rateLimitRemaining;
        this.rateLimitReset = rateLimitReset;
        this.idempotencyKey = idempotencyKey;
        this.headers = headers;
        this.concurrencyLimit = concurrencyLimit;
        this.concurrencyRemaining = concurrencyLimit == null ? null : (concurrencyRemaining == null ? 0 : concurrencyRemaining);
    }

    public int status() { return status; }
    /** X-Request-Id: quote it in support requests. */
    public String requestId() { return requestId; }
    /** X-Cost: the final charge of a billable call, when sent. */
    public String cost() { return cost; }
    /** X-RateLimit-Limit, or {@code null}. */
    public Integer rateLimitLimit() { return rateLimitLimit; }
    public Integer rateLimitRemaining() { return rateLimitRemaining; }
    public Integer rateLimitReset() { return rateLimitReset; }
    /** The Idempotency-Key the SDK sent (POST only). */
    public String idempotencyKey() { return idempotencyKey; }
    /** Response headers, lower-case names. */
    public Map<String, String> headers() { return headers; }
    /**
     * X-Concurrency-Limit: the limit of the concurrency pool a synchronous generation request counted
     * in; {@code null} when the pool is unlimited or the call is not one.
     */
    public Integer concurrencyLimit() { return concurrencyLimit; }
    /**
     * X-Concurrency-Remaining: how many more requests you can start now (the pool's free slots once
     * the request was admitted, or fewer when the API key's own concurrency limit leaves fewer), or
     * {@code null}.
     */
    public Integer concurrencyRemaining() { return concurrencyRemaining; }
}
