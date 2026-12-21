package ai.vber.sdk.internal;

import ai.vber.sdk.RequestOptions;
import ai.vber.sdk.ResponseMeta;
import ai.vber.sdk.VberClient;
import ai.vber.sdk.errors.ApiException;
import ai.vber.sdk.errors.ApiTimeoutException;
import ai.vber.sdk.errors.ConnectionException;
import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.models.ApiObject;
import java.io.IOException;
import java.io.InputStream;
import java.net.URI;
import java.net.URLEncoder;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.net.http.HttpTimeoutException;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.StringJoiner;
import java.util.UUID;
import java.util.concurrent.ThreadLocalRandom;

/**
 * Sends requests with java.net.http: authentication, Idempotency-Key, retries with backoff on
 * connection errors, timeouts, 409 request_in_progress, 429 and 503 (honouring Retry-After up to maxRetryDelay).
 */
public final class HttpCore {
    private static final Set<Integer> RETRY_STATUS = Set.of(409, 429, 503);
    /** Headers java.net.http sets itself and refuses to take from callers (e.g. from pre-signed upload instructions). */
    private static final Set<String> RESTRICTED = Set.of("connection", "content-length", "expect", "host", "upgrade");

    /** A prepared call. */
    public static final class Call {
        String method = "GET";
        String path;
        Map<String, Object> query = new LinkedHashMap<>();
        byte[] body;
        String contentType;
        Map<String, String> headers = new LinkedHashMap<>();
        boolean external;
        boolean redirectOk;

        public static Call get(String path) {
            Call c = new Call();
            c.path = path;
            return c;
        }

        public static Call post(String path, Object json) {
            Call c = new Call();
            c.method = "POST";
            c.path = path;
            c.body = Json.write(json).getBytes(StandardCharsets.UTF_8);
            c.contentType = "application/json";
            return c;
        }

        public static Call raw(String method, String path, byte[] body, String contentType) {
            Call c = new Call();
            c.method = method;
            c.path = path;
            c.body = body;
            c.contentType = contentType;
            return c;
        }

        public Call method(String m) { this.method = m; return this; }
        public Call query(String k, Object v) { if (v != null) { query.put(k, v); } return this; }
        public Call header(String k, String v) { headers.put(k, v); return this; }
        /** A CDN or pre-signed URL: no API key, no default headers, no Idempotency-Key. */
        public Call external() { this.external = true; return this; }
        public Call redirectOk() { this.redirectOk = true; return this; }
    }

    private final HttpClient http;
    private final String apiKey;
    private final String baseUrl;
    private final Duration timeout;
    private final int maxRetries;
    private final Duration maxRetryDelay;
    private final Map<String, String> defaultHeaders;
    private final Sleeper sleeper;

    /** Waits between attempts and polls (replaceable in tests). */
    @FunctionalInterface
    public interface Sleeper {
        void sleep(Duration d) throws InterruptedException;
    }

    public HttpCore(HttpClient http, String apiKey, String baseUrl, Duration timeout, int maxRetries, Duration maxRetryDelay,
                    Map<String, String> defaultHeaders, Sleeper sleeper) {
        this.http = http;
        this.apiKey = apiKey;
        this.baseUrl = baseUrl;
        this.timeout = timeout;
        this.maxRetries = maxRetries;
        this.maxRetryDelay = maxRetryDelay;
        this.defaultHeaders = Map.copyOf(defaultHeaders);
        this.sleeper = sleeper;
    }

    public String baseUrl() { return baseUrl; }

    /** Scheme, host (case-insensitive) and effective port: storage can share the API's host name on another port. */
    static boolean sameOrigin(URI a, URI b) {
        return String.valueOf(a.getScheme()).equalsIgnoreCase(String.valueOf(b.getScheme()))
                && String.valueOf(a.getHost()).equalsIgnoreCase(String.valueOf(b.getHost()))
                && portOf(a) == portOf(b);
    }

    private static int portOf(URI u) {
        if (u.getPort() != -1) return u.getPort();
        return defaultPort(u.getScheme());
    }

    private static int defaultPort(String scheme) {
        return "https".equalsIgnoreCase(scheme) ? 443 : "http".equalsIgnoreCase(scheme) ? 80 : -1;
    }

    /**
     * The host named in a transfer error, the same in every SDK: the lowercased host name, plus
     * {@code :port} only when the port is not the scheme's default.
     */
    public static String shownHost(URI u) {
        String host = String.valueOf(u.getHost()).toLowerCase(Locale.ROOT);
        if (host.indexOf(':') >= 0 && !host.startsWith("[")) {
            host = "[" + host + "]";
        }
        int port = u.getPort();
        return port == -1 || port == defaultPort(u.getScheme()) ? host : host + ":" + port;
    }

    public Duration timeout() { return timeout; }

    public void sleep(Duration d) {
        try {
            sleeper.sleep(d);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new VberException("interrupted", e);
        }
    }

    /** Sends the call; the body of a successful response is left unread (stream it or read it). */
    public Result send(Call call, RequestOptions opts) {
        RequestOptions o = opts == null ? RequestOptions.NONE : opts;
        String url = call.external ? call.path : baseUrl + call.path;
        if (!call.query.isEmpty()) {
            StringJoiner q = new StringJoiner("&");
            call.query.forEach((k, v) -> q.add(enc(k) + "=" + enc(String.valueOf(v))));
            url += "?" + q;
        }
        Map<String, String> headers = new LinkedHashMap<>();
        headers.put("User-Agent", "vber-sdk-java/" + VberClient.VERSION + " (java/" + System.getProperty("java.version") + ")");
        String key = null;
        Duration attemptTimeout = o.timeout() != null ? o.timeout() : timeout;
        if (!call.external) {
            headers.put("Accept", "application/json");
            headers.putAll(defaultHeaders);
            if (apiKey != null) {
                headers.put("Authorization", "Bearer " + apiKey);
            }
            if ("POST".equals(call.method)) {
                key = o.idempotencyKey() != null ? o.idempotencyKey() : "sdk-" + UUID.randomUUID();
                headers.put("Idempotency-Key", key);
            }
            if (o.waitSeconds() != null) {
                headers.put("Prefer", "wait=" + o.waitSeconds());
                Duration need = Duration.ofSeconds(o.waitSeconds() + 15L);
                if (attemptTimeout.compareTo(need) < 0) {
                    attemptTimeout = need;
                }
            }
        }
        if (call.contentType != null) {
            headers.put("Content-Type", call.contentType);
        }
        headers.putAll(call.headers);
        headers.putAll(o.headers());
        int retries = o.maxRetries() != null ? o.maxRetries() : maxRetries;
        URI uri = URI.create(url);

        for (int attempt = 0; ; attempt++) {
            boolean last = attempt >= retries;
            HttpRequest.Builder rb = HttpRequest.newBuilder(uri).timeout(attemptTimeout);
            headers.forEach((k, v) -> {
                if (!RESTRICTED.contains(k.toLowerCase(Locale.ROOT))) {
                    rb.header(k, v);
                }
            });
            rb.method(call.method, call.body == null ? HttpRequest.BodyPublishers.noBody() : HttpRequest.BodyPublishers.ofByteArray(call.body));
            HttpResponse<InputStream> resp;
            try {
                resp = http.send(rb.build(), HttpResponse.BodyHandlers.ofInputStream());
            } catch (HttpTimeoutException e) {
                if (!last) {
                    sleep(backoff(attempt));
                    continue;
                }
                throw new ApiTimeoutException("no response from " + uri.getHost() + " within " + attemptTimeout, e);
            } catch (IOException e) {
                if (!last) {
                    sleep(backoff(attempt));
                    continue;
                }
                throw new ConnectionException("connection to " + uri.getHost() + " failed: " + e.getMessage(), e);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new VberException("interrupted", e);
            }
            int status = resp.statusCode();
            ResponseMeta meta = meta(resp, key);
            if ((status >= 200 && status < 300) || (call.redirectOk && status >= 300 && status < 400)) {
                return new Result(resp, meta);
            }
            String text = readAll(resp.body());
            URI answered = resp.uri() != null ? resp.uri() : uri;
            ApiException err = call.external && !sameOrigin(answered, URI.create(baseUrl))
                    ? Errors.transfer(!"GET".equals(call.method), status, shownHost(answered), meta.headers())
                    : Errors.make(status, text, meta.headers());
            if (!last) {
                Duration delay = null;
                if (call.external && status >= 500) {
                    delay = backoff(attempt);
                } else if (!call.external && retryable(err)) {
                    if (err.retryAfter() != null) {
                        delay = err.retryAfter().compareTo(maxRetryDelay) <= 0 ? err.retryAfter() : null;
                    } else {
                        delay = backoff(attempt);
                    }
                }
                if (delay != null) {
                    sleep(delay);
                    continue;
                }
            }
            throw err;
        }
    }

    /** A JSON call decoded into a model class, with its meta attached. */
    public <T extends ApiObject> T json(Call call, RequestOptions opts, Class<T> cls) {
        Result r = send(call, opts);
        String text = readAll(r.response.body());
        try {
            T out = Json.MAPPER.readValue(text.isEmpty() ? "{}" : text, cls);
            out.attachMeta(r.meta);
            return out;
        } catch (IOException e) {
            throw new ApiException("invalid JSON in the response: " + text.substring(0, Math.min(200, text.length())), r.meta.status(),
                    null, null, null, r.meta.requestId(), null, null, r.meta.headers(), text);
        }
    }

    /** A successful response with its body unread. */
    public static final class Result {
        public final HttpResponse<InputStream> response;
        public final ResponseMeta meta;

        Result(HttpResponse<InputStream> response, ResponseMeta meta) {
            this.response = response;
            this.meta = meta;
        }
    }

    public static String readAll(InputStream in) {
        try (InputStream s = in) {
            return new String(s.readAllBytes(), StandardCharsets.UTF_8);
        } catch (IOException e) {
            throw new ConnectionException("reading the response failed: " + e.getMessage(), e);
        }
    }

    /**
     * A retried status, except a 409 that is not request_in_progress (a task that can no longer be
     * canceled stays so) and a 429 concurrency_limit_exceeded whose limit is 0 (the model is not
     * available to the account, or the API key's own limit is 0; waiting does not change that).
     */
    static boolean retryable(ApiException err) {
        Integer status = err.status();
        if (status == null || !RETRY_STATUS.contains(status)) {
            return false;
        }
        if (status == 409) {
            return err.code() == null || "request_in_progress".equals(err.code());
        }
        Object limit = err.details() == null ? null : err.details().get("limit");
        return !("concurrency_limit_exceeded".equals(err.code()) && limit instanceof Number && ((Number) limit).intValue() == 0);
    }

    static ResponseMeta meta(HttpResponse<?> resp, String key) {
        Map<String, String> h = new LinkedHashMap<>();
        for (Map.Entry<String, List<String>> e : resp.headers().map().entrySet()) {
            h.put(e.getKey().toLowerCase(Locale.ROOT), String.join(", ", e.getValue()));
        }
        return new ResponseMeta(resp.statusCode(), h.get("x-request-id"), h.get("x-cost"), intOrNull(h.get("x-ratelimit-limit")),
                intOrNull(h.get("x-ratelimit-remaining")), intOrNull(h.get("x-ratelimit-reset")), key, h,
                intOrNull(h.get("x-concurrency-limit")), intOrNull(h.get("x-concurrency-remaining")));
    }

    private static Integer intOrNull(String v) {
        try {
            return v == null ? null : Integer.valueOf(v.trim());
        } catch (NumberFormatException e) {
            return null;
        }
    }

    static Duration backoff(int attempt) {
        double base = Math.min(0.5 * Math.pow(2, attempt), 8.0);
        return Duration.ofMillis(Math.round(base * (1 - ThreadLocalRandom.current().nextDouble() * 0.25) * 1000));
    }

    private static String enc(String s) {
        return URLEncoder.encode(s, StandardCharsets.UTF_8).replace("+", "%20");
    }

    /** Escapes one path segment (an id). */
    public static String pathId(String id) {
        if (id == null || id.isEmpty()) {
            throw new IllegalArgumentException("an id is required");
        }
        return enc(id);
    }
}
