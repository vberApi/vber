package ai.vber.sdk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.vber.sdk.Support.Reply;
import ai.vber.sdk.Support.Server;
import ai.vber.sdk.errors.BadRequestException;
import ai.vber.sdk.errors.NotFoundException;
import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.models.FileDeleted;
import ai.vber.sdk.models.FileObject;
import ai.vber.sdk.models.FileUsage;
import ai.vber.sdk.params.FileCreateParams;
import ai.vber.sdk.params.FileListParams;
import ai.vber.sdk.params.FileUpdateParams;
import ai.vber.sdk.params.FileUploadParams;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

/** The asset library: files().list / update / delete / usage / downloadContent, and uploads to the library. */
class FilesLibraryTest {
    private static final String ID = "file_01MAB3PDGVF13BC6QRF30W7B7G";
    /** The content whose SHA-256 the library fixtures carry. */
    private static final byte[] CONTENT = "test".getBytes(StandardCharsets.US_ASCII);

    @SuppressWarnings("unchecked")
    private static Map<String, Object> castMap(Object o) {
        return (Map<String, Object>) o;
    }

    @SuppressWarnings("unchecked")
    private static Map<String, Object> requestBody(String fixture) {
        return (Map<String, Object>) ((Map<String, Object>) Support.fixture(fixture).get("request")).get("body");
    }

    /** The library create answer, with its upload pointed at the local storage server. */
    private static Map<String, Object> createdOn(Server storage) {
        Map<String, Object> created = new LinkedHashMap<>(Support.body("file_create_library"));
        Map<String, Object> upload = new LinkedHashMap<>(castMap(created.get("upload")));
        upload.put("url", storage.url() + "/up/fox.png?X-Amz-Signature=abc");
        created.put("upload", upload);
        return created;
    }

    @Test
    void listSendsTheFiltersAndWalksThePages() {
        Map<String, Object> first = Support.body("file_list");
        Map<String, Object> last = new LinkedHashMap<>(first);
        last.put("data", List.of(((List<?>) first.get("data")).get(0)));
        last.put("next_cursor", null);
        try (Server s = new Server((r, i) -> r.query != null && r.query.contains("cursor=") ? Reply.json(200, last) : Reply.of("file_list"))) {
            VberClient c = Support.client(s);
            Page<FileObject> page = c.files().list(new FileListParams().limit(2).folder("").recursive(true).type("image").tag("reference").q("red fox"));
            assertEquals("GET", s.call(0).method);
            assertEquals("/v1/files", s.call(0).path);
            assertEquals("limit=2&folder=&recursive=true&type=image&tag=reference&q=red%20fox", s.call(0).query);
            assertEquals("req_01M9T0SYNTHETIC0000000L03", page.meta().requestId());
            assertEquals(2, page.data().size());

            FileObject fox = page.data().get(0);
            assertEquals(ID, fox.id());
            assertEquals("library", fox.purpose());
            assertEquals("characters/fox", fox.folder());
            assertEquals(List.of("reference"), fox.tags());
            assertEquals("9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08", fox.sha256());
            assertNull(fox.expiresAt());
            assertNull(fox.upload());
            assertEquals(8, fox.media().width());
            assertEquals(8, fox.media().height());
            assertNull(fox.media().durationSeconds());
            assertNull(fox.media().fps());
            FileObject run = page.data().get(1);
            assertEquals("", run.folder());
            assertEquals(List.of(), run.tags());
            assertEquals(1048576L, run.size());
            assertEquals(1280, run.media().width());
            assertEquals(4.0, run.media().durationSeconds());
            assertEquals(24.0, run.media().fps());

            assertTrue(page.hasNextPage());
            List<String> ids = new ArrayList<>();
            for (FileObject f : page) {
                ids.add(f.id());
            }
            assertEquals(List.of(ID, "file_01MAB3PE2KEQ8A6T0V4N9C5XRD", ID), ids);
            assertEquals(2, s.calls.size());
            assertEquals("limit=2&folder=&recursive=true&type=image&tag=reference&q=red%20fox&cursor=file_01MAB3PE2KEQ8A6T0V4N9C5XRD", s.call(1).query);

            // No filter: no query at all (a folder that was not given is not sent as "").
            c.files().list();
            assertNull(s.call(2).query);
        }
    }

    @Test
    void updateDeleteUsage() {
        try (Server s = new Server((r, i) -> Reply.of(r.method.equals("PATCH") ? "file_update" : r.method.equals("DELETE") ? "file_delete" : "file_usage"))) {
            VberClient c = Support.client(s);
            FileObject f = c.files().update(ID, new FileUpdateParams().filename("fox-front.png").folder("characters/approved").tags(List.of("reference", "approved")));
            assertEquals("PATCH", s.call(0).method);
            assertEquals("/v1/files/" + ID, s.call(0).path);
            assertEquals(requestBody("file_update"), s.call(0).json());
            assertEquals("fox-front.png", f.filename());
            assertEquals("characters/approved", f.folder());
            assertEquals(List.of("reference", "approved"), f.tags());

            // Only the members set are sent; "" (the top level) and an empty tag list are sent as they are.
            c.files().update(ID, new FileUpdateParams().folder(""));
            assertEquals(Map.of("folder", ""), s.call(1).json());
            c.files().update(ID, new FileUpdateParams().tags(List.of()));
            assertEquals(Map.of("tags", List.of()), s.call(2).json());

            FileDeleted d = c.files().delete(ID);
            assertEquals("DELETE", s.call(3).method);
            assertEquals("/v1/files/" + ID, s.call(3).path);
            assertEquals(0, s.call(3).body.length);
            assertEquals(ID, d.id());
            assertEquals("file.deleted", d.object());
            assertTrue(d.deleted());

            FileUsage u = c.files().usage();
            assertEquals("GET", s.call(4).method);
            assertEquals("/v1/files/usage", s.call(4).path);
            assertEquals("file.usage", u.object());
            assertEquals(1048644L, u.bytesUsed());
            assertEquals(1073741824L, u.bytesLimit());
            assertEquals(2L, u.files());
            assertEquals(2, u.folders().size());
            assertEquals("", u.folders().get(0).path());
            assertEquals(1048576L, u.folders().get(0).bytes());
            assertEquals("characters/fox", u.folders().get(1).path());
            assertEquals(1L, u.folders().get(1).files());
            assertEquals(68L, u.folders().get(1).bytes());
            assertTrue(u.enabled());
            assertEquals(1797816000L, u.enabledAt());
            assertEquals("10.0000", u.minPaid());
            assertEquals("25.0000", u.paid());
            assertTrue(u.eligible());
        }
    }

    @Test
    void downloadContentFollowsTheRedirectWithoutTheKey(@TempDir Path dir) throws Exception {
        try (Server storage = new Server((r, i) -> Reply.bytes(200, "image/png", CONTENT));
             Server api = new Server((r, i) -> Reply.of("file_content").header("Location", storage.url() + "/library/fox?X-Amz-Signature=abc"))) {
            VberClient c = Support.client(api, new ArrayList<>(), b -> b.header("X-Secret", "s"));
            try (BinaryResponse body = c.files().downloadContent(ID)) {
                assertEquals("image/png", body.contentType());
                assertEquals("test", new String(body.bytes(), StandardCharsets.US_ASCII));
            }
            assertEquals("/v1/files/" + ID + "/content", api.call(0).path);
            assertTrue(api.call(0).header("Authorization").startsWith("Bearer "));
            assertEquals("s", api.call(0).header("X-Secret"));
            assertEquals("/library/fox", storage.call(0).path);
            assertEquals("X-Amz-Signature=abc", storage.call(0).query);
            assertNull(storage.call(0).header("Authorization"));
            assertNull(storage.call(0).header("X-Secret"));
            assertNull(storage.call(0).header("Idempotency-Key"));

            assertEquals(4, c.files().downloadContent(ID, RequestOptions.builder().header("X-Call", "1").build()).saveTo(dir.resolve("fox.png")));
            assertEquals("test", Files.readString(dir.resolve("fox.png")));
            assertEquals("1", api.call(1).header("X-Call"));
            assertNull(storage.call(1).header("X-Call"));
        }
    }

    @Test
    void downloadContentWithoutARedirect() {
        Map<String, Object> missing = Map.of("error", Map.of("type", "not_found_error", "code", "not_found", "message", "No such file.", "request_id", "req_x"));
        try (Server api = new Server((r, i) -> i == 0 ? Reply.json(404, missing) : Reply.json(200, Map.of()))) {
            VberClient c = Support.client(api);
            NotFoundException nf = assertThrows(NotFoundException.class, () -> c.files().downloadContent(ID));
            assertEquals(404, nf.status());
            assertEquals("not_found", nf.code());
            VberException e = assertThrows(VberException.class, () -> c.files().downloadContent(ID));
            assertEquals("expected a redirect to the file, got HTTP 200", e.getMessage());
        }
    }

    @Test
    void createWithLibraryOptions() {
        try (Server s = new Server((r, i) -> Reply.of("file_create_library"))) {
            Map<String, Object> want = requestBody("file_create_library");
            FileObject f = Support.client(s).files().create(FileCreateParams.of("fox.png", "image/png", 68).sha256((String) want.get("sha256"))
                    .purpose("library").folder("characters/fox").tags(List.of("reference")));
            assertEquals("POST", s.call(0).method);
            assertEquals("/v1/files", s.call(0).path);
            assertEquals(want, s.call(0).json());
            assertEquals("pending", f.status());
            assertEquals("library", f.purpose());
            assertNull(f.expiresAt());
            assertNull(f.url());
            assertNull(f.media());
            assertEquals("PUT", f.upload().method());
            assertEquals(1797817692L, f.upload().expiresAt());

            // The positional form is the one-off input it always was: nothing of the library in its body.
            Support.client(s).files().create("fox.png", "image/png", 68, null);
            assertEquals(Map.of("filename", "fox.png", "content_type", "image/png", "size", 68), s.call(1).json());
        }
    }

    @Test
    void uploadToTheLibrary() {
        try (Server storage = new Server((r, i) -> Reply.json(200, Map.of()))) {
            Map<String, Object> created = createdOn(storage);
            try (Server api = new Server((r, i) -> r.method.equals("POST") ? Reply.json(200, created) : Reply.of("file_create_duplicate"))) {
                VberClient c = Support.client(api, new ArrayList<>(), b -> b.header("X-Secret", "s"));
                FileObject f = c.files().upload(FileInput.of(CONTENT, "fox.png", "image/png"),
                        FileUploadParams.library().folder("characters/fox").tags(List.of("reference")));
                Map<String, Object> want = new LinkedHashMap<>(requestBody("file_create_library"));
                want.put("size", 4);
                assertEquals(want, api.call(0).json());
                assertEquals("PUT", storage.call(0).method);
                assertEquals("test", storage.call(0).text());
                assertEquals("image/png", storage.call(0).header("Content-Type"));
                assertNull(storage.call(0).header("Authorization"));
                assertNull(storage.call(0).header("X-Secret"));
                // Registered, sent, then waited for: the ready file of the GET is returned.
                assertEquals(2, api.calls.size());
                assertEquals("GET", api.call(1).method);
                assertEquals("/v1/files/" + ID, api.call(1).path);
                assertEquals("ready", f.status());
                assertNull(f.expiresAt());
                assertEquals(8, f.media().width());
            }
        }
    }

    @Test
    void uploadOfBytesTheLibraryHoldsSendsNothing() {
        try (Server api = new Server((r, i) -> Reply.of("file_create_duplicate"))) {
            FileObject f = Support.client(api).files().upload(FileInput.of(CONTENT, "fox.png", "image/png"),
                    FileUploadParams.library().folder("characters/fox").tags(List.of("reference")));
            assertEquals(1, api.calls.size());
            assertEquals("POST", api.call(0).method);
            assertEquals("library", api.call(0).json().get("purpose"));
            assertEquals(ID, f.id());
            assertEquals("ready", f.status());
            assertNull(f.upload());
            assertNotNull(f.meta());
        }
    }

    @Test
    void uploadWithoutInstructions() {
        Map<String, Object> pending = new LinkedHashMap<>(Support.body("file_create_duplicate"));
        pending.put("status", "pending");
        // The library holds the bytes but has not finished checking them: no PUT, the usual wait.
        try (Server api = new Server((r, i) -> i == 0 ? Reply.json(200, pending) : Reply.of("file_create_duplicate"))) {
            FileObject f = Support.client(api).files().upload(FileInput.of(CONTENT, "fox.png", "image/png"), FileUploadParams.library());
            assertEquals(List.of("POST", "GET"), List.of(api.call(0).method, api.call(1).method));
            assertEquals("ready", f.status());
        }
        // A one-off input without upload instructions stays the error it was.
        try (Server api = new Server((r, i) -> Reply.of("file_create_duplicate"))) {
            VberException e = assertThrows(VberException.class, () -> Support.client(api).files().upload(FileInput.of(CONTENT, "fox.png", "image/png")));
            assertEquals("the file has no upload instructions", e.getMessage());
            assertEquals(1, api.calls.size());
        }
    }

    @Test
    void oneOffUploadSendsNothingOfTheLibrary() {
        try (Server storage = new Server((r, i) -> Reply.json(200, Map.of()))) {
            Map<String, Object> created = new LinkedHashMap<>(Support.body("file_create"));
            Map<String, Object> upload = new LinkedHashMap<>(castMap(created.get("upload")));
            upload.put("url", storage.url() + "/up");
            created.put("upload", upload);
            Map<String, Object> ready = new LinkedHashMap<>(created);
            ready.remove("upload");
            ready.put("status", "ready");
            try (Server api = new Server((r, i) -> Reply.json(200, r.method.equals("POST") ? created : ready))) {
                FileObject f = Support.client(api).files().upload(FileInput.of(CONTENT, "fox.png", "image/png"));
                Map<String, Object> body = api.call(0).json();
                assertEquals(List.of("filename", "content_type", "size", "sha256"), new ArrayList<>(body.keySet()));
                assertFalse(body.containsKey("purpose"));
                assertFalse(body.containsKey("folder"));
                assertFalse(body.containsKey("tags"));
                assertEquals(1797903192L, f.expiresAt());
                assertNull(f.purpose());
                assertNull(f.tags());
            }
        }
    }

    @Test
    void enableOpensTheLibrary() {
        try (Server s = new Server((r, i) -> Reply.of("file_enable"))) {
            FileUsage u = Support.client(s).files().enable();
            assertEquals("POST", s.call(0).method);
            assertEquals("/v1/files/enable", s.call(0).path);
            assertEquals(0, s.call(0).body.length);
            assertEquals("file.usage", u.object());
            assertTrue(u.enabled());
            assertEquals(1797816000L, u.enabledAt());
            assertEquals("10.0000", u.minPaid());
            assertEquals("25.0000", u.paid());
            assertTrue(u.eligible());
            assertEquals(0L, u.files());
        }
        // Not paid enough in total: refused, and the message names both amounts.
        try (Server s = new Server((r, i) -> Reply.of("error_400_library_not_eligible"))) {
            BadRequestException e = assertThrows(BadRequestException.class, () -> Support.client(s).files().enable());
            assertEquals("invalid_parameter", e.code());
            assertNull(e.param());
            assertTrue(e.getMessage().contains("$10.0000 in total"));
        }
    }

    @Test
    void uploadNeverOpensTheLibrary() {
        try (Server api = new Server((r, i) -> Reply.of("error_400_library_not_open"))) {
            BadRequestException e = assertThrows(BadRequestException.class, () -> Support.client(api).files()
                    .upload(FileInput.of(CONTENT, "fox.png", "image/png"), FileUploadParams.library()));
            assertEquals("invalid_parameter", e.code());
            assertEquals("purpose", e.param());
            // Opening the library is the account's own act: nothing but the refused create was sent.
            assertEquals(1, api.calls.size());
            assertEquals("/v1/files", api.call(0).path);
        }
    }

    @Test
    void aFullLibraryIsABadRequestNamingSize() {
        try (Server api = new Server((r, i) -> Reply.of("error_400_library_full"))) {
            BadRequestException e = assertThrows(BadRequestException.class, () -> Support.client(api).files()
                    .create(FileCreateParams.of("fox.png", "image/png", 209715200L).sha256("9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08").purpose("library")));
            assertEquals(400, e.status());
            assertEquals("invalid_parameter", e.code());
            assertEquals("size", e.param());
            assertEquals("req_01M9T0SYNTHETIC0000000L08", e.requestId());
        }
    }
}
