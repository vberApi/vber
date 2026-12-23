package ai.vber.sdk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.vber.sdk.Support.Reply;
import ai.vber.sdk.Support.Server;
import ai.vber.sdk.errors.ApiTimeoutException;
import ai.vber.sdk.errors.BadRequestException;
import ai.vber.sdk.errors.ConflictException;
import ai.vber.sdk.errors.ConnectionException;
import ai.vber.sdk.errors.NotFoundException;
import ai.vber.sdk.errors.QueueFullException;
import ai.vber.sdk.errors.RateLimitException;
import ai.vber.sdk.errors.ServerException;
import ai.vber.sdk.errors.ServiceUnavailableException;
import ai.vber.sdk.errors.TaskNotCancellableException;
import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.models.Account;
import ai.vber.sdk.models.ChatCompletion;
import ai.vber.sdk.models.ModelDetail;
import ai.vber.sdk.models.ModelList;
import ai.vber.sdk.params.ChatCompletionParams;
import ai.vber.sdk.params.ModelListParams;
import ai.vber.sdk.params.TaskCreateParams;
import java.time.Duration;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;

class ClientTest {
    private static ChatCompletionParams chat() {
        return ChatCompletionParams.of("dev-chat").message("user", "hi");
    }

    @Test
    void baseUrlIsNormalisedAndValidated() {
        assertEquals("https://gw.example", VberClient.builder().apiKey("k").baseUrl("https://gw.example/v1/").build().baseUrl());
        assertThrows(VberException.class, () -> VberClient.builder().apiKey("k").baseUrl("ftp://x").build());
        if (System.getenv("VBER_API_KEY") == null) {
            assertThrows(VberException.class, () -> VberClient.builder().baseUrl("https://gw.example").build());
        }
    }

    @Test
    void retiringModel() {
        try (Server s = new Server((r, i) -> Reply.of(i == 0 ? "model_deprecated" : "model_retrieve"))) {
            VberClient c = VberClient.builder().anonymous().baseUrl(s.url()).build();
            ModelDetail m = c.models().retrieve("seedance-1-0-pro-fast");
            assertEquals("deprecated", m.status());
            assertEquals(Long.valueOf(1799625600L), m.retiresAt());
            assertEquals("seedance-2-5", m.replacement());
            // Both are absent for a model that is not being retired.
            m = c.models().retrieve("seedance-1-0-pro-fast");
            assertNull(m.retiresAt());
            assertNull(m.replacement());
        }
    }

    @Test
    void anonymousCatalogue() {
        try (Server s = new Server((r, i) -> Reply.of("models_list"))) {
            VberClient c = VberClient.builder().anonymous().baseUrl(s.url()).build();
            ModelList list = c.models().list(new ModelListParams().modality("video").locale("zh-TW"), RequestOptions.NONE);
            assertFalse(list.data().isEmpty());
            assertNull(s.call(0).header("Authorization"));
            assertEquals("modality=video&locale=zh-TW", s.call(0).query);
        }
    }

    @Test
    void headersAndMeta() {
        try (Server s = new Server((r, i) -> Reply.of("account"))) {
            Account a = Support.client(s, new ArrayList<>(), b -> b.header("X-Trace", "abc")).account().retrieve();
            Support.Req r = s.call(0);
            assertEquals("Bearer " + Support.KEY, r.header("Authorization"));
            assertTrue(r.header("User-Agent").startsWith("vber-sdk-java/0.2.4"));
            assertEquals("abc", r.header("X-Trace"));
            assertNull(r.header("Idempotency-Key"));
            assertEquals("account", a.object());
            assertEquals(Support.fixture("account").get("response") instanceof Map ? ((Map<?, ?>) ((Map<?, ?>) Support.fixture("account").get("response")).get("headers")).get("X-Request-Id") : null, a.meta().requestId());
            assertEquals(3000, a.meta().rateLimitLimit());
            assertTrue(a.concurrency().spend28d().matches("\\d+\\.\\d{4}"));
            assertNull(a.meta().concurrencyLimit());
            List<String> cats = new ArrayList<>();
            a.concurrency().categories().forEach(p -> cats.add(p.category()));
            assertEquals(List.of("text", "image", "video", "audio", "embedding"), cats);
            assertNull(a.concurrency().categories().get(2).model());
            assertNotNull(a.concurrency().categories().get(2).limit());
            assertEquals(28, a.concurrency().windowDays());
            assertTrue(a.concurrency().models().isEmpty());
        }
        try (Server s = new Server((r, i) -> Reply.of("chat_completion"))) {
            ChatCompletion r = Support.client(s).chat().completions().create(chat());
            assertEquals(50, r.meta().concurrencyLimit());
            assertEquals(49, r.meta().concurrencyRemaining());
        }
    }

    @Test
    void idempotencyKeys() {
        try (Server s = new Server((r, i) -> Reply.of("chat_completion"))) {
            VberClient c = Support.client(s);
            ChatCompletion r = c.chat().completions().create(chat().temperature(0.2).put("seed_hint", 7));
            String k = s.call(0).header("Idempotency-Key");
            assertTrue(k.matches("sdk-[0-9a-f-]{36}"), k);
            assertEquals(k, r.meta().idempotencyKey());
            assertEquals("0.0001", r.meta().cost());
            Map<String, Object> body = s.call(0).json();
            assertEquals(0.2, body.get("temperature"));
            assertEquals(7, body.get("seed_hint"));
            c.chat().completions().create(chat(), RequestOptions.builder().idempotencyKey("order-42").build());
            assertEquals("order-42", s.call(1).header("Idempotency-Key"));
            c.chat().completions().create(chat());
            assertNotEquals(k, s.call(2).header("Idempotency-Key"));
        }
    }

    @Test
    void retries503WithSameKeyHonouringRetryAfter() {
        List<Duration> sleeps = new ArrayList<>();
        try (Server s = new Server((r, i) -> i == 0 ? Reply.of("error_503") : Reply.of("chat_completion"))) {
            Support.client(s, sleeps, b -> b.maxRetries(2)).chat().completions().create(chat());
            assertEquals(2, s.calls.size());
            assertEquals(List.of(Duration.ofSeconds(1)), sleeps);
            assertEquals(s.call(0).header("Idempotency-Key"), s.call(1).header("Idempotency-Key"));
        }
    }

    @Test
    void longRetryAfterIsThrownAtOnce() {
        try (Server s = new Server((r, i) -> Reply.of("error_429").header("Retry-After", "120"))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(2));
            RateLimitException e = assertThrows(RateLimitException.class, () -> c.tasks().create(TaskCreateParams.of("m", Map.of())));
            assertEquals(Duration.ofSeconds(120), e.retryAfter());
            assertEquals(5, e.details().get("limit"));
            assertEquals("text", e.details().get("category"));
            assertTrue(e.details().containsKey("model") && e.details().get("model") == null);
            assertEquals(1, s.calls.size());
            assertEquals("{}", Support.JSON.valueToTree(s.call(0).json().get("input")).toString());
        }
    }

    @Test
    void conflictRetries() {
        try (Server s = new Server((r, i) -> Reply.of("error_409_not_cancellable"))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(2));
            TaskNotCancellableException e = assertThrows(TaskNotCancellableException.class, () -> c.tasks().cancel("task_1"));
            assertInstanceOf(ConflictException.class, e);
            assertEquals(1, s.calls.size());
        }
        Map<String, Object> busy = Map.of("error", Map.of("type", "conflict_error", "code", "request_in_progress", "message", "m", "request_id", "req_x"));
        try (Server s = new Server((r, i) -> i == 0 ? Reply.json(409, busy).header("Retry-After", "0") : Reply.of("task_create"))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(2));
            assertEquals("task", c.tasks().create(TaskCreateParams.of("m", Map.of())).object());
            assertEquals(2, s.calls.size());
            assertEquals(s.call(0).header("Idempotency-Key"), s.call(1).header("Idempotency-Key"));
        }
    }

    @Test
    void aRunningRequestIsWaitedForOutsideTheRetryCount() {
        Map<String, Object> busy = Map.of("error", Map.of("type", "conflict_error", "code", "request_in_progress", "message", "m", "request_id", "req_x"));
        // One retry, spent on the 503; the conflicts do not count.
        try (Server s = new Server((r, i) -> i == 0 ? Reply.of("error_503") : i < 20 ? Reply.json(409, busy) : Reply.of("task_create"))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(1));
            assertEquals("task", c.tasks().create(TaskCreateParams.of("m", Map.of())).object());
            assertEquals(21, s.calls.size());
            assertEquals(1, s.calls.stream().map(r -> r.header("Idempotency-Key")).distinct().count());
        }
        try (Server s = new Server((r, i) -> Reply.json(409, busy))) {
            List<Duration> sleeps = new ArrayList<>();
            VberClient c = Support.client(s, sleeps, b -> b.maxRetries(1));
            ConflictException e = assertThrows(ConflictException.class, () -> c.tasks().create(TaskCreateParams.of("m", Map.of())));
            long total = sleeps.stream().mapToLong(Duration::toMillis).sum();
            assertTrue(total > 590_000 && total <= 600_000, "waited " + total + " ms");
            String key = s.call(0).header("Idempotency-Key");
            assertEquals(key, e.idempotencyKey());
            assertTrue(e.getMessage().contains(key), e.getMessage());
        }
        try (Server s = new Server((r, i) -> Reply.json(409, busy))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(0));
            assertThrows(ConflictException.class, () -> c.tasks().create(TaskCreateParams.of("m", Map.of())));
            assertEquals(1, s.calls.size(), "no retries: thrown at once");
        }
    }

    @Test
    void aLostPostNamesItsKey() {
        VberClient c = VberClient.builder().apiKey("sk-vb-x").baseUrl("http://127.0.0.1:1").maxRetries(0).build();
        ConnectionException e = assertThrows(ConnectionException.class,
                () -> c.tasks().create(TaskCreateParams.of("m", Map.of()), RequestOptions.builder().idempotencyKey("order-42").build()));
        assertEquals("order-42", e.idempotencyKey());
        assertTrue(e.getMessage().contains("order-42"), e.getMessage());
        assertNull(assertThrows(ConnectionException.class, () -> c.account().retrieve()).idempotencyKey());
    }

    @Test
    void unreadableAnswersCarryTheirKey() {
        String chunk = "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\n";
        String failed = "data: {\"error\":{\"type\":\"api_error\",\"code\":\"generation_failed\",\"message\":\"m\"}}\n\n";
        java.util.function.Consumer<VberClient> chat = c -> c.chat().completions().stream(chat()).finalCompletion();
        java.util.function.Consumer<VberClient> create = c -> c.tasks().create(TaskCreateParams.of("m", Map.of()));
        // Named in the message where the result is not known; an error event says how the request ended.
        unreadable(chunk + failed, chat, false);
        unreadable(chunk + "data: oops\n\n", chat, true);
        unreadable(chunk, chat, true);
        unreadable("<html>", create, true);

        java.io.InputStream cut = new java.io.InputStream() {
            @Override
            public int read() throws java.io.IOException { throw new java.io.IOException("reset"); }
        };
        ResponseMeta meta = new ResponseMeta(200, null, null, null, null, null, "order-42", Map.of());
        for (org.junit.jupiter.api.function.Executable read : List.<org.junit.jupiter.api.function.Executable>of(
                () -> new ChatCompletionStream(cut, meta).finalCompletion(), () -> new BinaryResponse(cut, null, meta).bytes())) {
            ConnectionException e = assertThrows(ConnectionException.class, read);
            assertEquals("order-42", e.idempotencyKey());
            assertTrue(e.getMessage().contains("order-42"), e.getMessage());
        }
    }

    private static void unreadable(String body, java.util.function.Consumer<VberClient> call, boolean named) {
        Reply answer = new Reply();
        answer.body = body.getBytes(java.nio.charset.StandardCharsets.UTF_8);
        try (Server s = new Server((r, i) -> answer)) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b);
            VberException e = assertThrows(VberException.class, () -> call.accept(c));
            String key = s.call(0).header("Idempotency-Key");
            assertNotNull(key);
            assertEquals(key, e.idempotencyKey(), e.getMessage());
            assertEquals(named, e.getMessage().contains(key), e.getMessage());
        }
    }

    @Test
    void poolRefusals() {
        Map<String, Object> zero = Map.of("error", Map.of("type", "rate_limit_error", "code", "concurrency_limit_exceeded", "message", "m", "request_id", "req_x",
                "details", Map.of("limit", 0, "in_use", 0, "category", "video", "model", "m")));
        try (Server s = new Server((r, i) -> Reply.json(429, zero).header("Retry-After", "0"))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(2));
            assertThrows(RateLimitException.class, () -> c.tasks().create(TaskCreateParams.of("m", Map.of())));
            assertEquals(1, s.calls.size(), "a pool whose limit is 0 is not retried");
        }
        try (Server s = new Server((r, i) -> i == 0 ? Reply.of("error_429").header("Retry-After", "0") : Reply.of("chat_completion"))) {
            Support.client(s, new ArrayList<>(), b -> b.maxRetries(2)).chat().completions().create(chat());
            assertEquals(2, s.calls.size(), "a full pool is retried");
        }
        try (Server s = new Server((r, i) -> Reply.of("error_429_queue_full"))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(2));
            QueueFullException e = assertThrows(QueueFullException.class, () -> c.tasks().create(TaskCreateParams.of("seedance-1-0-pro-fast", Map.of())));
            assertInstanceOf(RateLimitException.class, e);
            assertEquals(Duration.ofSeconds(90), e.retryAfter());
            assertEquals(Map.of("limit", 2, "in_use", 2, "category", "video", "model", "seedance-1-0-pro-fast", "queued", 100, "queue_limit", 100), e.details());
            assertEquals(1, s.calls.size(), "90 s is above maxRetryDelay");
        }
    }

    @Test
    void retriesExhaustedAnd400NotRetried() {
        try (Server s = new Server((r, i) -> Reply.of("error_503").header("Retry-After", "0"))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(2));
            ServiceUnavailableException e = assertThrows(ServiceUnavailableException.class, () -> c.account().retrieve());
            assertInstanceOf(ServerException.class, e);
            assertEquals(3, s.calls.size());
        }
        try (Server s = new Server((r, i) -> Reply.of("error_400"))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(2));
            BadRequestException e = assertThrows(BadRequestException.class, () -> c.tasks().create(TaskCreateParams.of("m", Map.of("duration", 99))));
            assertEquals("duration", e.param());
            assertEquals(1, s.calls.size());
        }
    }

    @Test
    void connectionErrorsAndTimeouts() {
        VberClient refused = VberClient.builder().apiKey("k").baseUrl("http://127.0.0.1:1").maxRetries(1).sleeper(d -> { }).build();
        assertThrows(ConnectionException.class, () -> refused.account().retrieve());
        try (Server s = new Server((r, i) -> {
            Thread.sleep(400);
            return Reply.of("account");
        })) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.timeout(Duration.ofMillis(100)));
            assertThrows(ApiTimeoutException.class, () -> c.account().retrieve());
        }
    }

    @Test
    void idsAreEncodedAndRequired() {
        try (Server s = new Server((r, i) -> Reply.of("error_404_task"))) {
            VberClient c = Support.client(s);
            assertThrows(NotFoundException.class, () -> c.tasks().retrieve("a/b?c"));
            assertEquals("/v1/tasks/a%2Fb%3Fc", s.call(0).rawPath);
            assertThrows(IllegalArgumentException.class, () -> c.tasks().retrieve(""));
        }
    }
}
