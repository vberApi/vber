package ai.vber.sdk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.vber.sdk.Support.Reply;
import ai.vber.sdk.Support.Req;
import ai.vber.sdk.Support.Server;
import ai.vber.sdk.errors.ConnectionException;
import ai.vber.sdk.errors.DownloadException;
import ai.vber.sdk.errors.NotFoundException;
import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.internal.Json;
import ai.vber.sdk.models.OutputFile;
import ai.vber.sdk.models.SavedFile;
import ai.vber.sdk.models.Task;
import java.net.InetAddress;
import java.net.ServerSocket;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.stream.Collectors;
import java.util.stream.Stream;
import org.junit.jupiter.api.DynamicTest;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.TestFactory;
import org.junit.jupiter.api.io.TempDir;

/** Results of several files: what each file is, the names they are saved under, and saving them all. */
class OutputsTest {
    private static final List<String> OBJ = List.of("model.obj", "model.mtl", "model_base_color.png", "model_normal.png", "part-1.zip");

    @TempDir
    Path dir;

    @SuppressWarnings("unchecked")
    private static List<Map<String, Object>> cases() {
        return (List<Map<String, Object>>) Support.fixture("output_files").get("cases");
    }

    private static Task task(Object output, Object... fields) {
        Map<String, Object> t = new LinkedHashMap<>(Map.of("id", "task_1", "status", "succeeded"));
        t.put("output", output);
        for (int i = 0; i < fields.length; i += 2) {
            t.put((String) fields[i], fields[i + 1]);
        }
        return Json.MAPPER.convertValue(t, Task.class);
    }

    /** The output of the OBJ set, its files served under base with query on their links. */
    @SuppressWarnings("unchecked")
    private static Map<String, Object> objSet(String base, String query) {
        Map<String, Object> out = (Map<String, Object>) cases().stream()
                .filter(c -> ((String) c.get("name")).startsWith("an OBJ")).findFirst().orElseThrow().get("output");
        out.put("model_url", ((String) out.get("model_url")).replace("https://cdn.vber.ai", base) + query);
        for (Map<String, Object> e : (List<Map<String, Object>>) out.get("outputs")) {
            e.put("url", ((String) e.get("url")).replace("https://cdn.vber.ai", base) + query);
        }
        return out;
    }

    private static Reply ok(String body) { return Reply.bytes(200, "application/octet-stream", body.getBytes(StandardCharsets.UTF_8)); }

    private static boolean api(Req r) { return r.path.startsWith("/v1/tasks/"); }

    private static List<String> names(List<OutputFile> files) { return files.stream().map(OutputFile::filename).collect(Collectors.toList()); }

    @TestFactory
    Stream<DynamicTest> everyFileOnceWithASafeName() {
        return cases().stream().map(c -> DynamicTest.dynamicTest((String) c.get("name"), () -> {
            Task task = task(c.get("output"));
            List<Map<String, Object>> got = new ArrayList<>();
            for (OutputFile f : task.outputFiles()) {
                Map<String, Object> m = new LinkedHashMap<>();
                m.put("url", f.url());
                m.put("type", f.type());
                m.put("role", f.role());
                m.put("format", f.format());
                m.put("name", f.name());
                m.put("index", f.index());
                m.put("content_type", f.contentType());
                m.put("size", f.size());
                m.put("filename", f.filename());
                got.add(m);
            }
            assertEquals(Json.write(c.get("files")), Json.write(got));
            assertEquals(got.stream().map(m -> m.get("url")).collect(Collectors.toList()), task.outputUrls());
            List<String> lower = names(task.outputFiles()).stream().map(n -> n.toLowerCase(Locale.ROOT)).collect(Collectors.toList());
            assertEquals(lower.size(), new HashSet<>(lower).size());
            assertTrue(lower.stream().noneMatch(n -> n.contains("/") || n.contains("\\") || n.startsWith(".")));
        }));
    }

    @Test
    void aWebhookEventCarriesTheSameFiles() {
        String body = Json.write(Map.of("id", "evt_1", "object", "event", "type", "task.succeeded", "created_at", 1,
                "data", Map.of("id", "task_1", "status", "succeeded", "output", objSet("https://c", ""))));
        Instant now = Instant.now();
        Task task = Webhooks.task(Webhooks.verify(body.getBytes(StandardCharsets.UTF_8), Webhooks.sign(body, "whsec_x", now), List.of("whsec_x"), Duration.ofMinutes(5), now));
        assertEquals(OBJ, names(task.outputFiles()));
    }

    @Test
    void aSetKeepsItsNamesAndWhatIsThereIsSkipped() throws Exception {
        try (Server s = new Server((r, i) -> ok(r.path))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.header("X-Secret", "s"));
            Task task = task(objSet(s.url(), ""));
            List<SavedFile> saved = c.tasks().downloadAll(task, dir.resolve("out"));
            assertEquals(OBJ.stream().map(n -> dir.resolve("out/task_1").resolve(n)).collect(Collectors.toList()),
                    saved.stream().map(SavedFile::path).collect(Collectors.toList()));
            assertEquals("/r7d/d2/model.mtl", Files.readString(saved.get(1).path()));
            assertEquals(17, saved.get(1).bytes());
            assertTrue(s.calls.stream().allMatch(r -> r.header("Authorization") == null && r.header("X-Secret") == null));
            assertTrue(c.tasks().downloadAll(task, dir.resolve("out")).stream().allMatch(SavedFile::skipped));
            assertEquals(5, s.calls.size());
        }
    }

    @TestFactory
    @SuppressWarnings("unchecked")
    Stream<DynamicTest> aSetOpensFromItsFolder() {
        return cases().stream().filter(c -> c.containsKey("references")).map(c -> DynamicTest.dynamicTest((String) c.get("name"), () -> {
            Map<String, String> bodies = (Map<String, String>) c.get("bodies");
            try (Server s = new Server((r, i) -> Reply.bytes(200, "image/jpeg", bodies.get("https://cdn.vber.ai" + r.rawPath).getBytes(StandardCharsets.UTF_8)))) {
                Object output = Json.MAPPER.readValue(Json.write(c.get("output")).replace("https://cdn.vber.ai", s.url()), Map.class);
                Path out = dir.resolve(String.valueOf(bodies.size()));
                for (SavedFile f : Support.client(s, new ArrayList<>(), b -> b).tasks().downloadAll(task(output), out)) {
                    assertEquals(f.file().size(), f.bytes());
                }
                for (Map<String, String> ref : (List<Map<String, String>>) c.get("references")) {
                    assertTrue(Files.readString(out.resolve("task_1").resolve(ref.get("in"))).contains(ref.get("says")), ref::toString);
                    assertTrue(Files.isRegularFile(out.resolve("task_1").resolve(ref.get("finds"))), ref::toString);
                }
            }
        }));
    }

    @Test
    void oneFailedFileLeavesTheOthersAndTheNextCallFetchesOnlyIt() {
        AtomicBoolean broken = new AtomicBoolean(true);
        Map<String, Object> state = new LinkedHashMap<>(Map.of("id", "task_1", "status", "succeeded"));
        try (Server s = new Server((r, i) -> api(r) ? Reply.json(200, state)
                : broken.get() && r.path.matches(".*(model\\.mtl|normal\\.png)") ? Reply.bytes(404, "text/plain", new byte[0]) : ok("x"))) {
            state.put("output", objSet(s.url(), ""));
            Task task = task(objSet(s.url(), ""));
            DownloadException e = assertThrows(DownloadException.class, () -> Support.client(s).tasks().downloadAll(task, dir));
            assertEquals(List.of("model.mtl", "model_normal.png"), names(new ArrayList<>(e.failed().keySet())));
            assertInstanceOf(NotFoundException.class, e.failed().values().iterator().next());
            assertEquals(3, e.saved().size());
            assertEquals("task_1", e.taskId());
            assertTrue(e.getMessage().contains("2 of 5 files") && e.getMessage().contains("model.mtl: "), e.getMessage());
            assertEquals(6, s.calls.size(), "the links did not change: the task is read again once");
            broken.set(false);
            assertEquals(List.of(true, false, true, false, true),
                    Support.client(s).tasks().downloadAll(task, dir).stream().map(SavedFile::skipped).collect(Collectors.toList()));
            assertEquals(8, s.calls.size());
        }
    }

    @Test
    void anExpiredLinkIsRenewed() {
        Map<String, Object> state = new LinkedHashMap<>(Map.of("id", "task_1", "status", "succeeded"));
        try (Server s = new Server((r, i) -> api(r) ? Reply.json(200, state) : "sig=new".equals(r.query) ? ok("x") : Reply.bytes(403, "text/plain", new byte[0]))) {
            state.put("output", objSet(s.url(), "?sig=new"));
            List<SavedFile> saved = Support.client(s).tasks().downloadAll(task(objSet(s.url(), "?sig=old")), dir);
            assertEquals(5, saved.size());
            assertTrue(saved.stream().allMatch(f -> f.file().url().endsWith("sig=new")));
            assertEquals(1 + 1 + 5, s.calls.size());
        }
    }

    @Test
    void aFileWithoutAnExtensionGetsThatOfItsType() {
        try (Server s = new Server((r, i) -> Reply.bytes(200, "model/gltf-binary; x=1", new byte[4]))) {
            Task task = task(Map.of("model_url", s.url() + "/a/output"));
            assertEquals("model.glb", Support.client(s).tasks().downloadAll(task, dir).get(0).path().getFileName().toString());
            assertTrue(Support.client(s).tasks().downloadAll(task, dir).get(0).skipped());
        }
    }

    @Test
    void aCutDownloadLeavesNoPartialFile() throws Exception {
        try (ServerSocket cut = new ServerSocket(0, 1, InetAddress.getLoopbackAddress()); Server s = new Server((r, i) -> ok("x"))) {
            Thread t = new Thread(() -> {
                try (Socket c = cut.accept()) {
                    c.getInputStream().read(new byte[8192]);
                    c.getOutputStream().write("HTTP/1.1 200 OK\r\nContent-Length: 9\r\n\r\nhalf".getBytes(StandardCharsets.US_ASCII));
                } catch (java.io.IOException ignored) {
                    // The test then fails on its assertions.
                }
            });
            t.start();
            Task task = task(Map.of("model_url", "http://127.0.0.1:" + cut.getLocalPort() + "/m.glb", "thumbnail_url", s.url() + "/t.png"));
            DownloadException e = assertThrows(DownloadException.class, () -> Support.client(s).tasks().downloadAll(task, dir));
            assertInstanceOf(ConnectionException.class, e.failed().values().iterator().next());
            try (Stream<Path> left = Files.list(dir.resolve("task_1"))) {
                assertEquals(List.of("thumbnail.png"), left.map(p -> p.getFileName().toString()).collect(Collectors.toList()));
            }
            t.join();
        }
    }

    @Test
    void nothingToDownloadIsSaid() {
        try (Server s = new Server((r, i) -> Reply.bytes(500, "text/plain", new byte[0]))) {
            Object set = objSet(s.url(), "");
            Map.of("they have expired", task(null, "output_expired", true), "no result files", task(Map.of("text", "{}")),
                    "only succeeded", task(set, "status", "failed"), "not a task id", task(set, "id", "../../up"))
                    .forEach((want, task) -> {
                        VberException e = assertThrows(VberException.class, () -> Support.client(s).tasks().downloadAll(task, dir.resolve("none")));
                        assertTrue(e.getMessage().contains(want), e.getMessage());
                    });
            assertEquals(0, s.calls.size());
            assertFalse(Files.exists(dir.resolve("none")));
        }
    }

    @Test
    void contentTypesOf3dAndDocuments() {
        assertEquals("model/gltf-binary", FileInput.guess("a.GLB"));
        assertEquals("application/pdf", FileInput.guess("a.pdf"));
        assertEquals(".jpg", FileInput.extension("image/jpeg"));
        assertEquals("", FileInput.extension(null));
        assertNull(FileInput.guess("a"));
    }
}
