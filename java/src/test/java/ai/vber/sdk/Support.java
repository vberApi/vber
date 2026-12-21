package ai.vber.sdk;

import com.fasterxml.jackson.core.type.TypeReference;
import com.fasterxml.jackson.databind.ObjectMapper;
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpServer;
import java.io.IOException;
import java.io.UncheckedIOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.ArrayList;
import java.util.Base64;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/** Test helpers: the shared recorded fixtures served by a JDK HttpServer. */
final class Support {
    static final String KEY = "sk-vb-UnitTestKey000000000000000000000000000000";
    static final ObjectMapper JSON = new ObjectMapper();
    static final Path ROOT = Path.of("..").toAbsolutePath().normalize();

    private Support() {
    }

    static Map<String, Object> fixture(String name) {
        try {
            return JSON.readValue(Files.readString(ROOT.resolve("fixtures/" + name + ".json")), new TypeReference<Map<String, Object>>() { });
        } catch (IOException e) {
            throw new UncheckedIOException(e);
        }
    }

    @SuppressWarnings("unchecked")
    static Map<String, Object> body(String name) {
        return (Map<String, Object>) ((Map<String, Object>) fixture(name).get("response")).get("body");
    }

    /** A recorded request. */
    static final class Req {
        final String method;
        final String path;
        final String rawPath;
        final String query;
        final Map<String, String> headers;
        final byte[] body;

        Req(HttpExchange ex, byte[] body) {
            this.method = ex.getRequestMethod();
            this.path = ex.getRequestURI().getPath();
            this.rawPath = ex.getRequestURI().getRawPath();
            this.query = ex.getRequestURI().getRawQuery();
            Map<String, String> h = new LinkedHashMap<>();
            ex.getRequestHeaders().forEach((k, v) -> h.put(k.toLowerCase(Locale.ROOT), String.join(",", v)));
            this.headers = h;
            this.body = body;
        }

        String header(String name) { return headers.get(name.toLowerCase(Locale.ROOT)); }

        String text() { return new String(body, StandardCharsets.UTF_8); }

        Map<String, Object> json() {
            try {
                return JSON.readValue(body, new TypeReference<Map<String, Object>>() { });
            } catch (IOException e) {
                throw new UncheckedIOException(e);
            }
        }
    }

    /** A canned reply. */
    static final class Reply {
        int status = 200;
        Map<String, String> headers = new LinkedHashMap<>();
        byte[] body = new byte[0];

        static Reply of(String fixture) {
            return of(fixture(fixture));
        }

        @SuppressWarnings("unchecked")
        static Reply of(Map<String, Object> fx) {
            Map<String, Object> r = (Map<String, Object>) fx.getOrDefault("response", fx);
            Reply out = new Reply();
            out.status = ((Number) r.get("status")).intValue();
            ((Map<String, Object>) r.getOrDefault("headers", Map.of())).forEach((k, v) -> out.headers.put(k, String.valueOf(v)));
            try {
                if (r.containsKey("body")) {
                    out.body = JSON.writeValueAsBytes(r.get("body"));
                } else if (r.containsKey("body_text")) {
                    out.body = ((String) r.get("body_text")).getBytes(StandardCharsets.UTF_8);
                } else if (r.containsKey("body_base64")) {
                    out.body = Base64.getDecoder().decode((String) r.get("body_base64"));
                }
            } catch (IOException e) {
                throw new UncheckedIOException(e);
            }
            return out;
        }

        static Reply json(int status, Object body) {
            Reply out = new Reply();
            out.status = status;
            out.headers.put("Content-Type", "application/json");
            try {
                out.body = JSON.writeValueAsBytes(body);
            } catch (IOException e) {
                throw new UncheckedIOException(e);
            }
            return out;
        }

        static Reply bytes(int status, String type, byte[] body) {
            Reply out = new Reply();
            out.status = status;
            out.headers.put("Content-Type", type);
            out.body = body;
            return out;
        }

        Reply header(String k, String v) {
            headers.put(k, v);
            return this;
        }
    }

    @FunctionalInterface
    interface Handler {
        Reply handle(Req req, int index) throws Exception;
    }

    /** A local server that records every request. */
    static final class Server implements AutoCloseable {
        final HttpServer http;
        final List<Req> calls = Collections.synchronizedList(new ArrayList<>());

        Server(Handler handler) {
            try {
                http = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
            } catch (IOException e) {
                throw new UncheckedIOException(e);
            }
            http.createContext("/", ex -> {
                byte[] body = ex.getRequestBody().readAllBytes();
                Req req = new Req(ex, body);
                int i;
                synchronized (calls) {
                    i = calls.size();
                    calls.add(req);
                }
                try {
                    Reply r = handler.handle(req, i);
                    r.headers.forEach((k, v) -> ex.getResponseHeaders().add(k, v));
                    ex.sendResponseHeaders(r.status, r.body.length == 0 ? -1 : r.body.length);
                    if (r.body.length > 0) {
                        ex.getResponseBody().write(r.body);
                    }
                } catch (Exception e) {
                    ex.sendResponseHeaders(599, -1);
                } finally {
                    ex.close();
                }
            });
            http.start();
        }

        String url() { return "http://127.0.0.1:" + http.getAddress().getPort(); }

        Req call(int i) { return calls.get(i); }

        @Override
        public void close() { http.stop(0); }
    }

    /** A client against the server, without retries, recording waits instead of sleeping. */
    static VberClient client(Server s, List<Duration> sleeps, java.util.function.UnaryOperator<VberClient.Builder> tweak) {
        VberClient.Builder b = VberClient.builder().apiKey(KEY).baseUrl(s.url()).maxRetries(0).sleeper(sleeps::add);
        return tweak.apply(b).build();
    }

    static VberClient client(Server s) {
        return client(s, new ArrayList<>(), b -> b);
    }
}
