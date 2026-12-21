package ai.vber.sdk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.vber.sdk.Support.Reply;
import ai.vber.sdk.Support.Server;
import ai.vber.sdk.errors.NotFoundException;
import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.internal.HttpCore;
import ai.vber.sdk.internal.Json;
import ai.vber.sdk.models.Task;
import java.io.ByteArrayInputStream;
import java.io.InputStream;
import java.net.Authenticator;
import java.net.CookieHandler;
import java.net.ProxySelector;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpHeaders;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.Executor;
import java.util.function.Function;
import javax.net.ssl.SSLContext;
import javax.net.ssl.SSLParameters;
import javax.net.ssl.SSLSession;
import org.junit.jupiter.api.Test;

/** Transfers to and from hosts other than the API: the host shown in errors, redirects of result downloads. */
class TransferTest {
    @Test
    void transferErrorsNameTheHostTheSameWayInEverySdk() {
        Map<String, String> table = new LinkedHashMap<>();
        table.put("HTTPS://CDN.Example:443/x", "cdn.example");
        table.put("https://cdn.example:8443/x", "cdn.example:8443");
        table.put("http://CDN.example:80/x", "cdn.example");
        table.put("http://cdn.example:443/x", "cdn.example:443");
        table.put("http://localhost:59100/x", "localhost:59100");
        table.put("https://[2001:DB8::1]:443/x", "[2001:db8::1]");
        table.put("http://[2001:db8::1]:8080/x", "[2001:db8::1]:8080");
        table.put("https://user:pw@Storage.Test/x", "storage.test");
        table.forEach((url, host) -> assertEquals(host, HttpCore.shownHost(URI.create(url)), url));
    }

    private static Task task(String url) {
        Map<String, Object> out = new LinkedHashMap<>(Support.body("task_succeeded"));
        out.put("output", Map.of("video_url", url));
        return Json.MAPPER.convertValue(out, Task.class);
    }

    @Test
    void resultDownloadsFollowRedirectsWithoutTheKey() throws Exception {
        try (Server cdn2 = new Server((r, i) -> r.path.equals("/c") ? Reply.bytes(200, "video/mp4", new byte[] {1, 2, 3})
                : Reply.bytes(404, "application/xml", "<Error><BucketName>b</BucketName></Error>".getBytes(StandardCharsets.UTF_8)));
             Server cdn = new Server((r, i) -> r.path.equals("/a") ? Reply.bytes(302, "text/plain", new byte[0]).header("Location", "/b")
                     : Reply.bytes(307, "text/plain", new byte[0]).header("Location", cdn2.url() + (r.query != null ? "/gone" : "/c")));
             Server api = new Server((r, i) -> Reply.json(500, Map.of()))) {
            VberClient c = Support.client(api, new ArrayList<>(), b -> b.header("X-Secret", "s"));
            assertEquals(3, c.tasks().download(task(cdn.url() + "/a"), 0).bytes().length);
            assertEquals(List.of("/a", "/b"), List.of(cdn.call(0).path, cdn.call(1).path));
            for (Support.Req r : List.of(cdn.call(0), cdn.call(1), cdn2.call(0))) {
                assertNull(r.header("Authorization"));
                assertNull(r.header("X-Secret"));
            }
            // The error names the host that answered, after the redirects.
            NotFoundException nf = assertThrows(NotFoundException.class, () -> c.tasks().download(task(cdn.url() + "/b?x=1"), 0));
            assertEquals("404 could not download the file: HTTP 404 from " + cdn2.url().replaceFirst("^http://", ""), nf.getMessage());
            assertEquals(0, api.calls.size());
        }
    }

    @Test
    void resultDownloadsStopAfterFiveRedirects() {
        try (Server cdn = new Server((r, i) -> Reply.bytes(302, "text/plain", new byte[0]).header("Location", "/hop" + i));
             Server api = new Server((r, i) -> Reply.json(500, Map.of()))) {
            VberException e = assertThrows(VberException.class, () -> Support.client(api).tasks().download(task(cdn.url() + "/start"), 0));
            assertTrue(e.getMessage().contains("too many redirects"), e.getMessage());
            assertEquals(6, cdn.calls.size());
        }
    }

    @Test
    void resultDownloadsRefuseAnHttpsToHttpRedirect() {
        StubHttp http = new StubHttp(u -> u.getScheme().equals("https") ? 302 : 200);
        VberClient c = VberClient.builder().apiKey(Support.KEY).baseUrl("https://api.vber.ai").maxRetries(0).httpClient(http).build();
        VberException e = assertThrows(VberException.class, () -> c.tasks().download(task("https://cdn.example/a"), 0));
        assertTrue(e.getMessage().contains("from https to http"), e.getMessage());
        assertEquals(List.of(URI.create("https://cdn.example/a")), http.sent);
    }

    /** An HttpClient answering from a function, with a Location to http://cdn.example/b on redirects. */
    static final class StubHttp extends HttpClient {
        final Function<URI, Integer> status;
        final List<URI> sent = new ArrayList<>();

        StubHttp(Function<URI, Integer> status) { this.status = status; }

        @Override
        @SuppressWarnings("unchecked")
        public <T> HttpResponse<T> send(HttpRequest req, HttpResponse.BodyHandler<T> handler) {
            sent.add(req.uri());
            int code = status.apply(req.uri());
            HttpHeaders headers = HttpHeaders.of(code == 302 ? Map.of("location", List.of("http://cdn.example/b")) : Map.of(), (a, b) -> true);
            InputStream body = new ByteArrayInputStream(new byte[] {1});
            return (HttpResponse<T>) new HttpResponse<InputStream>() {
                @Override public int statusCode() { return code; }
                @Override public HttpRequest request() { return req; }
                @Override public Optional<HttpResponse<InputStream>> previousResponse() { return Optional.empty(); }
                @Override public HttpHeaders headers() { return headers; }
                @Override public InputStream body() { return body; }
                @Override public Optional<SSLSession> sslSession() { return Optional.empty(); }
                @Override public URI uri() { return req.uri(); }
                @Override public Version version() { return Version.HTTP_1_1; }
            };
        }

        @Override public <T> CompletableFuture<HttpResponse<T>> sendAsync(HttpRequest r, HttpResponse.BodyHandler<T> h) { throw new UnsupportedOperationException(); }
        @Override public <T> CompletableFuture<HttpResponse<T>> sendAsync(HttpRequest r, HttpResponse.BodyHandler<T> h, HttpResponse.PushPromiseHandler<T> p) { throw new UnsupportedOperationException(); }
        @Override public Optional<CookieHandler> cookieHandler() { return Optional.empty(); }
        @Override public Optional<Duration> connectTimeout() { return Optional.empty(); }
        @Override public Redirect followRedirects() { return Redirect.NEVER; }
        @Override public Optional<ProxySelector> proxy() { return Optional.empty(); }
        @Override public SSLContext sslContext() { return null; }
        @Override public SSLParameters sslParameters() { return null; }
        @Override public Optional<Authenticator> authenticator() { return Optional.empty(); }
        @Override public Version version() { return Version.HTTP_1_1; }
        @Override public Optional<Executor> executor() { return Optional.empty(); }
    }
}
