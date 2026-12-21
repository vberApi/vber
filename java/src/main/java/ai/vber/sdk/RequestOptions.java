package ai.vber.sdk;

import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.Map;

/** Per-call options: {@code RequestOptions.builder().idempotencyKey("order-42").build()}. */
public final class RequestOptions {
    /** No overrides. */
    public static final RequestOptions NONE = builder().build();

    private final String idempotencyKey;
    private final Duration timeout;
    private final Integer maxRetries;
    private final Map<String, String> headers;
    private final Integer waitSeconds;

    private RequestOptions(Builder b) {
        this.idempotencyKey = b.idempotencyKey;
        this.timeout = b.timeout;
        this.maxRetries = b.maxRetries;
        this.headers = Map.copyOf(b.headers);
        this.waitSeconds = b.waitSeconds;
    }

    public static Builder builder() {
        return new Builder();
    }

    public String idempotencyKey() { return idempotencyKey; }
    public Duration timeout() { return timeout; }
    public Integer maxRetries() { return maxRetries; }
    public Map<String, String> headers() { return headers; }
    /** Prefer: wait=N seconds (task and video creation). */
    public Integer waitSeconds() { return waitSeconds; }

    public Builder toBuilder() {
        Builder b = new Builder();
        b.idempotencyKey = idempotencyKey;
        b.timeout = timeout;
        b.maxRetries = maxRetries;
        b.headers.putAll(headers);
        b.waitSeconds = waitSeconds;
        return b;
    }

    public static final class Builder {
        private String idempotencyKey;
        private Duration timeout;
        private Integer maxRetries;
        private final Map<String, String> headers = new LinkedHashMap<>();
        private Integer waitSeconds;

        /** Idempotency-Key of a POST (default: generated per call, reused by its retries). */
        public Builder idempotencyKey(String key) { this.idempotencyKey = key; return this; }
        /** Timeout of one attempt (until the response headers for streams and downloads). */
        public Builder timeout(Duration timeout) { this.timeout = timeout; return this; }
        public Builder maxRetries(int n) { this.maxRetries = n; return this; }
        public Builder header(String name, String value) { this.headers.put(name, value); return this; }
        /**
         * Prefer: wait=N (1–60 s) on task and video creation: the call returns as soon as the task
         * finishes, or its current state after N seconds.
         */
        public Builder wait(Duration d) {
            this.waitSeconds = (int) Math.max(1, Math.min(60, Math.round(d.toMillis() / 1000.0)));
            return this;
        }
        public RequestOptions build() { return new RequestOptions(this); }
    }
}
