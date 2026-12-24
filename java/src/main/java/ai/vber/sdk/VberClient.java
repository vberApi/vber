package ai.vber.sdk;

import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.internal.HttpCore;
import ai.vber.sdk.resources.Resources;
import java.net.URI;
import java.net.http.HttpClient;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * The vber.ai API client. Thread-safe; build one and share it.
 *
 * <pre>{@code
 * VberClient client = VberClient.builder().build();   // VBER_API_KEY from the environment
 * Task task = client.tasks().run(TaskCreateParams.of("seedance-2-5", Map.of("prompt", "A red fox")), null);
 * client.tasks().downloadTo(task, Path.of("fox.mp4"));
 * }</pre>
 */
public final class VberClient {
    public static final String VERSION = "0.3.0";
    public static final String DEFAULT_BASE_URL = "https://api.vber.ai";

    private final String baseUrl;
    private final Resources.Models models;
    private final Resources.Chat chat;
    private final Resources.Embeddings embeddings;
    private final Resources.Images images;
    private final Resources.Audio audio;
    private final Resources.Tasks tasks;
    private final Resources.Videos videos;
    private final Resources.Files files;
    private final Resources.AccountResource account;
    private final Resources.Messages messages;
    private final Resources.Responses responses;
    private final Webhooks webhooks;

    private VberClient(Builder b) {
        String key = b.anonymous ? null : (b.apiKey != null ? b.apiKey : System.getenv("VBER_API_KEY"));
        if (!b.anonymous && (key == null || key.isBlank())) {
            throw new VberException("Missing API key: use apiKey(...) or set VBER_API_KEY (anonymous() for catalogue calls).");
        }
        String base = b.baseUrl != null ? b.baseUrl : System.getenv("VBER_BASE_URL");
        if (base == null || base.isBlank()) {
            base = DEFAULT_BASE_URL;
        }
        base = base.trim().replaceAll("/+$", "");
        if (base.endsWith("/v1")) {
            base = base.substring(0, base.length() - 3);
        }
        URI u;
        try {
            u = URI.create(base);
        } catch (IllegalArgumentException e) {
            throw new VberException("invalid base URL: " + base, e);
        }
        if (!("https".equals(u.getScheme()) || "http".equals(u.getScheme())) || u.getHost() == null) {
            throw new VberException("invalid base URL: " + base);
        }
        this.baseUrl = base;
        HttpClient http = b.httpClient != null ? b.httpClient
                : HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(30)).followRedirects(HttpClient.Redirect.NEVER).build();
        HttpCore core = new HttpCore(http, key == null ? null : key.trim(), base, b.timeout, b.maxRetries, b.maxRetryDelay, b.headers,
                b.sleeper != null ? b.sleeper : d -> Thread.sleep(d.toMillis()));
        this.models = new Resources.Models(core);
        this.chat = new Resources.Chat(core);
        this.embeddings = new Resources.Embeddings(core);
        this.images = new Resources.Images(core);
        this.audio = new Resources.Audio(core);
        this.tasks = new Resources.Tasks(core);
        this.videos = new Resources.Videos(core);
        this.files = new Resources.Files(core);
        this.account = new Resources.AccountResource(core);
        this.messages = new Resources.Messages(core);
        this.responses = new Resources.Responses(core);
        List<String> secrets = new ArrayList<>(b.webhookSecrets);
        if (secrets.isEmpty() && System.getenv("VBER_WEBHOOK_SECRET") != null) {
            secrets.add(System.getenv("VBER_WEBHOOK_SECRET"));
        }
        this.webhooks = new Webhooks(secrets);
    }

    public static Builder builder() {
        return new Builder();
    }

    /** The resolved API origin (without /v1). */
    public String baseUrl() { return baseUrl; }
    public Resources.Models models() { return models; }
    public Resources.Chat chat() { return chat; }
    public Resources.Embeddings embeddings() { return embeddings; }
    public Resources.Images images() { return images; }
    public Resources.Audio audio() { return audio; }
    public Resources.Tasks tasks() { return tasks; }
    public Resources.Videos videos() { return videos; }
    public Resources.Files files() { return files; }
    public Resources.AccountResource account() { return account; }
    public Resources.Messages messages() { return messages; }
    public Resources.Responses responses() { return responses; }
    public Webhooks webhooks() { return webhooks; }

    /** Client configuration. */
    public static final class Builder {
        private String apiKey;
        private boolean anonymous;
        private String baseUrl;
        private Duration timeout = Duration.ofMinutes(10);
        private int maxRetries = 2;
        private Duration maxRetryDelay = Duration.ofSeconds(60);
        private final Map<String, String> headers = new LinkedHashMap<>();
        private HttpClient httpClient;
        private final List<String> webhookSecrets = new ArrayList<>();
        private HttpCore.Sleeper sleeper;

        /** The API key (default VBER_API_KEY). */
        public Builder apiKey(String key) { this.apiKey = key; return this; }
        /** No key: only the public catalogue can be called. */
        public Builder anonymous() { this.anonymous = true; return this; }
        /** API origin, with or without /v1 (default VBER_BASE_URL, then the production API). */
        public Builder baseUrl(String url) { this.baseUrl = url; return this; }
        /** Timeout of one attempt (default 10 minutes; until the headers for streams and downloads). */
        public Builder timeout(Duration d) { this.timeout = d; return this; }
        /**
         * Retries after connection errors, timeouts, 429 and 503 (default 2); 0 also turns off the wait,
         * up to 10 minutes, for a request answered 409 request_in_progress.
         */
        public Builder maxRetries(int n) { this.maxRetries = n; return this; }
        /** Longest Retry-After waited out automatically (default 60 s); longer ones are thrown. */
        public Builder maxRetryDelay(Duration d) { this.maxRetryDelay = d; return this; }
        /** A header sent with every API request (never to result downloads). */
        public Builder header(String name, String value) { this.headers.put(name, value); return this; }
        /**
         * The java.net.http client. Keep redirects off (NEVER): the SDK follows result redirects
         * itself, without the key.
         */
        public Builder httpClient(HttpClient client) { this.httpClient = client; return this; }
        /** Webhook signing secret(s) for webhooks() (default VBER_WEBHOOK_SECRET). */
        public Builder webhookSecret(String... secrets) { this.webhookSecrets.addAll(List.of(secrets)); return this; }
        /** Replaces the waits between retries and polls (tests). */
        public Builder sleeper(HttpCore.Sleeper s) { this.sleeper = s; return this; }

        public VberClient build() { return new VberClient(this); }
    }
}
