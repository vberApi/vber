package ai.vber.sdk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTimeoutPreemptively;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.vber.sdk.Support.Reply;
import ai.vber.sdk.Support.Server;
import ai.vber.sdk.errors.ApiException;
import ai.vber.sdk.errors.ApiTimeoutException;
import ai.vber.sdk.errors.ConnectionException;
import ai.vber.sdk.errors.InternalServerException;
import ai.vber.sdk.errors.TaskFailedException;
import ai.vber.sdk.errors.WaitTimeoutException;
import ai.vber.sdk.internal.Json;
import ai.vber.sdk.models.ChatCompletion;
import ai.vber.sdk.models.ChatCompletionChunk;
import ai.vber.sdk.models.Task;
import ai.vber.sdk.params.ChatCompletionParams;
import ai.vber.sdk.params.TaskCreateParams;
import ai.vber.sdk.resources.PollGrace;
import ai.vber.sdk.resources.Resources.WaitOptions;
import java.io.IOException;
import java.io.InputStream;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.ArrayList;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.stream.Collectors;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

/** Connections lost or stalled while a body is read, and polling through failures. */
class BrokenConnectionTest {
    private static final ChatCompletionParams CHAT = ChatCompletionParams.of("m").message("user", "hi");

    /** Answers the n-th connection with the n-th reply (the last one repeats): a body, and what follows it. */
    private static final class RawServer implements AutoCloseable {
        final ServerSocket socket;
        final List<String> requests = Collections.synchronizedList(new ArrayList<>());
        private final List<Socket> open = Collections.synchronizedList(new ArrayList<>());

        RawServer(Raw... replies) throws IOException {
            socket = new ServerSocket(0, 50, InetAddress.getByName("127.0.0.1"));
            Thread t = new Thread(() -> {
                try {
                    for (int i = 0; ; i++) {
                        serve(socket.accept(), replies[Math.min(i, replies.length - 1)]);
                    }
                } catch (IOException e) {
                    // closed
                }
            });
            t.setDaemon(true);
            t.start();
        }

        private void serve(Socket s, Raw r) throws IOException {
            open.add(s);
            InputStream in = s.getInputStream();
            StringBuilder head = new StringBuilder();
            while (head.indexOf("\r\n\r\n") < 0) {
                head.append((char) in.read());
            }
            java.util.regex.Matcher m = java.util.regex.Pattern.compile("(?i)content-length: (\\d+)").matcher(head);
            in.readNBytes(m.find() ? Integer.parseInt(m.group(1)) : 0);
            requests.add(head.toString());
            byte[] body = r.body.getBytes(StandardCharsets.UTF_8);
            s.getOutputStream().write(("HTTP/1.1 " + r.status + " X\r\nContent-Type: " + r.type + "\r\nContent-Length: " + (body.length + r.missing)
                    + "\r\nConnection: close\r\n\r\n").getBytes(StandardCharsets.US_ASCII));
            s.getOutputStream().write(body);
            s.getOutputStream().flush();
            if (!r.stall) {
                s.close();
            }
        }

        String url() { return "http://127.0.0.1:" + socket.getLocalPort(); }

        @Override
        public void close() throws IOException {
            socket.close();
            for (Socket s : open) {
                s.close();
            }
        }
    }

    private static final class Raw {
        final int status;
        final String type;
        final String body;
        final int missing;
        final boolean stall;

        Raw(int status, String type, String body, int missing, boolean stall) {
            this.status = status;
            this.type = type;
            this.body = body;
            this.missing = missing;
            this.stall = stall;
        }

        static Raw json(Object body) { return new Raw(200, "application/json", Json.write(body), 0, false); }
    }

    private static VberClient client(RawServer s) {
        return VberClient.builder().apiKey(Support.KEY).baseUrl(s.url()).timeout(Duration.ofMillis(400)).maxRetries(1).sleeper(d -> { }).build();
    }

    private static Task task(String url) {
        Map<String, Object> out = new LinkedHashMap<>(Support.body("task_succeeded"));
        out.put("output", Map.of("video_url", url));
        return Json.MAPPER.convertValue(out, Task.class);
    }

    @Test
    void aBodyLostMidwayIsRetriedWithTheSameKey() throws Exception {
        for (int status : new int[] {200, 400}) {
            for (boolean stall : new boolean[] {false, true}) {
                Raw broken = new Raw(status, "application/json", "{\"id\":", 500, stall);
                try (RawServer s = new RawServer(broken, Raw.json(Support.body("chat_completion")))) {
                    ChatCompletion done = assertTimeoutPreemptively(Duration.ofSeconds(10), () -> client(s).chat().completions().create(CHAT));
                    assertEquals("0.0001", done.usage().cost());
                    List<String> keys = s.requests.stream().map(r -> r.replaceAll("(?is).*idempotency-key: (\\S+).*", "$1")).collect(Collectors.toList());
                    assertEquals(2, keys.size());
                    assertTrue(keys.get(0).startsWith("sdk-"), keys.get(0));
                    assertEquals(keys.get(0), keys.get(1));
                }
                try (RawServer s = new RawServer(broken)) {
                    ConnectionException e = assertTimeoutPreemptively(Duration.ofSeconds(10),
                            () -> assertThrows(ConnectionException.class, () -> client(s).account().retrieve()));
                    assertEquals(stall ? ApiTimeoutException.class : ConnectionException.class, e.getClass());
                    assertNull(e.taskId());
                    assertEquals(2, s.requests.size());
                }
            }
        }
    }

    @Test
    void aStreamLostMidwayThrowsAndIsNotRetried() throws Exception {
        String event = "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"one\"}}]}\n\n";
        try (RawServer s = new RawServer(new Raw(200, "text/event-stream", event, 500, false))) {
            try (ChatCompletionStream stream = client(s).chat().completions().stream(CHAT)) {
                assertThrows(ConnectionException.class, () -> {
                    for (ChatCompletionChunk c : stream) {
                        assertEquals("one", c.choices().get(0).delta().content());
                    }
                });
            }
            assertEquals(1, s.requests.size());
        }
    }

    @Test
    void streamsAndDownloadsAreNotBoundedAfterTheirHeaders() throws Exception {
        try (RawServer s = new RawServer(new Raw(200, "video/mp4", "film", 1, true));
             InputStream body = client(s).tasks().download(task(s.url() + "/v.mp4"), 0).body()) {
            assertEquals('f', body.read());
            Thread.sleep(700); // past the timeout of the attempt
            s.open.get(0).getOutputStream().write('!');
            assertEquals("ilm!", new String(body.readAllBytes(), StandardCharsets.US_ASCII));
        }
    }

    @Test
    void aDownloadLostMidwayLeavesNoFileBehind(@TempDir Path dir) throws Exception {
        Path old = Files.writeString(dir.resolve("old.mp4"), "old");
        try (RawServer s = new RawServer(new Raw(200, "video/mp4", "x".repeat(20000), 500, false))) {
            VberClient c = client(s);
            Task t = task(s.url() + "/v.mp4");
            assertThrows(ConnectionException.class, () -> c.tasks().download(t, 0).bytes());
            assertThrows(ConnectionException.class, () -> c.tasks().downloadTo(t, dir.resolve("new.mp4")));
            assertThrows(ConnectionException.class, () -> c.tasks().downloadTo(t, old));
            assertEquals(3, s.requests.size());
        }
        try (java.util.stream.Stream<Path> files = Files.list(dir)) {
            assertEquals(List.of(old), files.collect(Collectors.toList()));
        }
        assertEquals("old", Files.readString(old));
        try (RawServer s = new RawServer(new Raw(200, "video/mp4", "film", 0, false))) {
            assertEquals(4, client(s).tasks().downloadTo(task(s.url() + "/v.mp4"), old));
        }
        assertEquals("film", Files.readString(old));
    }

    @Test
    void savingFollowsLinksKeepsPermissionsAndWritesDevicesDirectly(@TempDir Path dir) throws Exception {
        Path old = Files.writeString(dir.resolve("old.mp4"), "old");
        boolean posix = dir.getFileSystem().supportedFileAttributeViews().contains("posix");
        if (posix) {
            Files.setPosixFilePermissions(old, java.nio.file.attribute.PosixFilePermissions.fromString("rw-r-----"));
        }
        Path link = dir.resolve("link.mp4");
        try {
            Files.createSymbolicLink(link, old);
        } catch (UnsupportedOperationException | IOException e) {
            link = null;
        }
        try (RawServer s = new RawServer(new Raw(200, "video/mp4", "film", 0, false))) {
            VberClient c = client(s);
            Task t = task(s.url() + "/v.mp4");
            if (link != null) {
                assertEquals(4, c.tasks().downloadTo(t, link));
                assertTrue(Files.isSymbolicLink(link), "the link stays a link");
                assertEquals("film", Files.readString(old));
            }
            if (posix) {
                assertEquals("rw-r-----", java.nio.file.attribute.PosixFilePermissions.toString(Files.getPosixFilePermissions(old)));
                Path devNull = Path.of("/dev/null");
                if (Files.exists(devNull)) {
                    assertEquals(4, c.tasks().downloadTo(t, devNull));
                }
                // A directory where no file can be created: the writable file there is written in place.
                Path locked = Files.createDirectory(dir.resolve("locked"));
                Path inside = Files.writeString(locked.resolve("v.mp4"), "old content");
                Files.setPosixFilePermissions(locked, java.nio.file.attribute.PosixFilePermissions.fromString("r-xr-xr-x"));
                try {
                    if (!Files.isWritable(locked)) { // root writes anywhere
                        assertEquals(4, c.tasks().downloadTo(t, inside));
                        assertEquals("film", Files.readString(inside));
                        assertThrows(ai.vber.sdk.errors.VberException.class, () -> c.tasks().downloadTo(t, locked.resolve("fresh.mp4")));
                    }
                } finally {
                    Files.setPosixFilePermissions(locked, java.nio.file.attribute.PosixFilePermissions.fromString("rwxr-xr-x"));
                }
            }
        }
        try (java.util.stream.Stream<Path> files = Files.list(dir)) {
            assertTrue(files.noneMatch(f -> f.getFileName().toString().endsWith(".part")));
        }
    }

    @Test
    void aConnectionErrorNamesOnlyTheHost() throws Exception {
        int port;
        try (ServerSocket gone = new ServerSocket(0, 1, InetAddress.getByName("127.0.0.1"))) {
            port = gone.getLocalPort();
        }
        String signed = "http://127.0.0.1:" + port + "/v.mp4?X-Amz-Signature=s3cr3t&X-Amz-Credential=AKIDEXAMPLE";
        try (RawServer s = new RawServer(Raw.json(Support.body("task_succeeded")))) {
            ConnectionException e = assertThrows(ConnectionException.class, () -> client(s).tasks().download(task(signed), 0));
            for (String secret : new String[] {"s3cr3t", "AKIDEXAMPLE", "v.mp4", "?"}) {
                assertFalse(e.getMessage().contains(secret), e.getMessage());
            }
            assertTrue(e.getMessage().contains("127.0.0.1"), e.getMessage());
        }
        assertEquals("Couldn't connect to server",
                ai.vber.sdk.internal.HttpCore.reason(new IOException("Couldn't connect to server for \"" + signed + "\".")));
        assertEquals("ConnectException", ai.vber.sdk.internal.HttpCore.reason(new java.net.ConnectException()));
    }

    @Test
    void aFailedPollDoesNotEndTheWait() {
        Map<String, Object> queued = Support.body("task_create");
        Map<String, Object> done = Support.body("task_succeeded");
        List<Reply> replies = List.of(Reply.json(200, queued),
                Reply.json(500, Map.of("error", Map.of("code", "internal_error", "message", "m"))),
                Reply.json(408, Map.of()),
                Reply.json(429, Map.of()).header("Retry-After", "7"),
                Reply.json(503, Map.of()).header("Retry-After", "90"),
                Reply.json(200, done));
        List<Duration> sleeps = new ArrayList<>();
        List<String> seen = new ArrayList<>();
        Duration second = Duration.ofSeconds(1);
        try (Server s = new Server((r, i) -> replies.get(i))) {
            Task t = Support.client(s, sleeps, b -> b).tasks().run(TaskCreateParams.of("v", Map.of()),
                    WaitOptions.defaults().pollInterval(second).maxPollInterval(second).onUpdate(u -> seen.add(u.status())),
                    RequestOptions.builder().header("X-Trace", "abc").idempotencyKey("order-42").build());
            assertEquals("succeeded", t.status());
            assertEquals(6, s.calls.size());
            assertEquals("order-42", s.call(0).header("Idempotency-Key"));
            for (Support.Req poll : s.calls.subList(1, 6)) {
                assertEquals("abc", poll.header("X-Trace"));
                assertNull(poll.header("Prefer"));
                assertNull(poll.header("Idempotency-Key"));
            }
        }
        assertEquals(List.of(second, second, second, Duration.ofSeconds(7), Duration.ofSeconds(30)), sleeps);
        assertEquals(List.of((String) queued.get("status"), "succeeded"), seen);

        // The very first poll of an await by id is a poll like any other; the options reach it.
        try (Server s = new Server((r, i) -> i == 0 ? Reply.json(502, Map.of()) : Reply.json(200, done))) {
            RequestOptions o = RequestOptions.builder().header("X-Trace", "abc").build();
            assertEquals("succeeded", Support.client(s).tasks().await("task_1", null, o).status());
            assertEquals(List.of("abc", "abc"), s.calls.stream().map(r -> r.header("X-Trace")).collect(Collectors.toList()));
        }
    }

    @Test
    void aStalledPollIsCutWhereTheWaitEnds() throws Exception {
        try (RawServer s = new RawServer(new Raw(200, "application/json", "{\"id\":", 500, true))) {
            VberClient c = VberClient.builder().apiKey(Support.KEY).baseUrl(s.url()).build(); // the default timeout and retries
            WaitOptions fast = WaitOptions.defaults().pollInterval(Duration.ofMillis(30));

            // The 5 minutes without an answer come first.
            PollGrace.set(c.tasks(), Duration.ofMillis(400));
            ApiTimeoutException e = assertTimeoutPreemptively(Duration.ofSeconds(5),
                    () -> assertThrows(ApiTimeoutException.class, () -> c.tasks().await("task_1", fast)));
            assertEquals("task_1", e.taskId());

            // maxWait comes first, with and without a state seen before.
            PollGrace.set(c.tasks(), Duration.ofSeconds(3));
            fast.maxWait(Duration.ofMillis(400));
            Task seen = Json.MAPPER.convertValue(Map.of("id", "task_1", "status", "processing"), Task.class);
            for (Task last : new Task[] {null, seen}) {
                WaitTimeoutException w = assertTimeoutPreemptively(Duration.ofSeconds(5), () -> assertThrows(WaitTimeoutException.class,
                        () -> { if (last == null) c.tasks().await("task_1", fast); else c.tasks().await(last, fast); }));
                assertEquals("task_1", w.taskId());
                assertEquals("task_1", w.task().id());
            }
        }
    }

    @Test
    void aPermanentPollFailureNamesTheTask() {
        Map<String, Object> queued = Support.body("task_create");
        String id = (String) queued.get("id");
        TaskCreateParams params = TaskCreateParams.of("v", Map.of());

        // Unreachable for longer than the grace: the last poll error.
        try (Server s = new Server((r, i) -> i == 0 ? Reply.json(200, queued)
                : Reply.json(500, Map.of("error", Map.of("code", "internal_error", "message", "boom"))))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.sleeper(d -> Thread.sleep(d.toMillis())));
            PollGrace.set(c.tasks(), Duration.ofSeconds(3)); // its last poll still gets 100 ms (a thirtieth)
            WaitOptions fast = WaitOptions.defaults().pollInterval(Duration.ofMillis(30));
            InternalServerException e = assertThrows(InternalServerException.class, () -> c.tasks().run(params, fast));
            assertEquals(id, e.taskId());
            assertEquals("500 internal_error: boom (task " + id + ")", e.getMessage());
            assertTrue(e.toString().contains(id));
            assertTrue(s.calls.size() > 2);

            // The wait's own maximum comes first: the wait timeout, with the last state seen.
            PollGrace.set(c.tasks(), Duration.ofMinutes(5));
            Task last = Json.MAPPER.convertValue(queued, Task.class);
            WaitTimeoutException w = assertThrows(WaitTimeoutException.class, () -> c.tasks().await(last, fast.maxWait(Duration.ofMillis(100))));
            assertEquals(id, w.taskId());
        }

        // An answer about the request itself ends the wait at once.
        Map<String, Object> zero = Map.of("error", Map.of("code", "concurrency_limit_exceeded", "message", "m", "details", Map.of("limit", 0)));
        for (int status : new int[] {401, 403, 404, 429}) {
            try (Server s = new Server((r, i) -> i == 0 ? Reply.json(200, queued) : Reply.json(status, zero))) {
                ApiException e = assertThrows(ApiException.class, () -> Support.client(s).tasks().run(params, null));
                assertEquals(status, e.status());
                assertEquals(id, e.taskId());
                assertEquals(2, s.calls.size());
            }
        }

        Map<String, Object> failed = new LinkedHashMap<>(queued);
        failed.put("status", "failed");
        try (Server s = new Server((r, i) -> Reply.json(200, failed))) {
            TaskFailedException e = assertThrows(TaskFailedException.class, () -> Support.client(s).tasks().run(params, null));
            assertEquals(id, e.taskId());
            assertFalse(e.getMessage().contains("(task"), e.getMessage());
        }
    }
}
