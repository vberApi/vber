package ai.vber.sdk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import ai.vber.sdk.Support.Reply;
import ai.vber.sdk.Support.Server;
import ai.vber.sdk.errors.ApiTimeoutException;
import ai.vber.sdk.errors.BillingException;
import ai.vber.sdk.errors.FileRejectedException;
import ai.vber.sdk.errors.GenerationFailedException;
import ai.vber.sdk.errors.MaxCostEstimateExceededException;
import ai.vber.sdk.errors.NotFoundException;
import ai.vber.sdk.errors.PermissionDeniedException;
import ai.vber.sdk.errors.TaskFailedException;
import ai.vber.sdk.errors.TaskNotCancellableException;
import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.errors.WaitTimeoutException;
import ai.vber.sdk.internal.Json;
import ai.vber.sdk.models.ChatCompletion;
import ai.vber.sdk.models.ChatCompletionChunk;
import ai.vber.sdk.models.EmbeddingsResponse;
import ai.vber.sdk.models.FileObject;
import ai.vber.sdk.models.ImagesResponse;
import ai.vber.sdk.models.Message;
import ai.vber.sdk.models.Quote;
import ai.vber.sdk.models.Response;
import ai.vber.sdk.models.StreamEvent;
import ai.vber.sdk.models.Task;
import ai.vber.sdk.models.TranscriptionResponse;
import ai.vber.sdk.models.Video;
import ai.vber.sdk.params.ChatCompletionParams;
import ai.vber.sdk.params.EmbeddingParams;
import ai.vber.sdk.params.ImageEditParams;
import ai.vber.sdk.params.ImageGenerateParams;
import ai.vber.sdk.params.MessageParams;
import ai.vber.sdk.params.ModelListParams;
import ai.vber.sdk.params.ResponseParams;
import ai.vber.sdk.params.SpeechParams;
import ai.vber.sdk.params.TaskCreateParams;
import ai.vber.sdk.params.TaskListParams;
import ai.vber.sdk.params.TranscriptionParams;
import ai.vber.sdk.params.VideoCreateParams;
import ai.vber.sdk.params.VideoListParams;
import ai.vber.sdk.resources.Resources.WaitOptions;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.time.Duration;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

class ResourcesTest {
    private static ChatCompletionParams chat() {
        return ChatCompletionParams.of("dev-chat").message("user", "Write a one-line tagline about red foxes.");
    }

    @Test
    void chatCreateAndStream() {
        try (Server s = new Server((r, i) -> Reply.of(r.text().contains("\"stream\":true") ? "chat_stream" : "chat_completion"))) {
            VberClient c = Support.client(s);
            ChatCompletion out = c.chat().completions().create(chat());
            assertEquals(out.meta().cost(), out.usage().cost());
            try (ChatCompletionStream st = c.chat().completions().stream(chat())) {
                assertEquals("text/event-stream", s.call(1).header("Accept"));
                String text = st.text();
                assertFalse(text.isEmpty());
                assertEquals("0.0001", st.usage().cost());
                try (ChatCompletionStream again = c.chat().completions().stream(chat())) {
                    ChatCompletion fin = again.finalCompletion();
                    assertEquals(text, fin.text());
                    assertEquals("stop", fin.choices().get(0).finishReason());
                    assertEquals(st.usage().totalTokens(), fin.usage().totalTokens());
                }
                assertThrows(IllegalStateException.class, st::iterator);
            }
        }
    }

    @Test
    void streamErrorEvent() {
        String sse = "data: {\"id\":\"req_1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hi\"},\"finish_reason\":null}]}\n\n"
                + "data: {\"error\":{\"type\":\"api_error\",\"code\":\"generation_failed\",\"message\":\"Generation failed.\",\"request_id\":\"req_1\"}}\n\ndata: [DONE]\n\n";
        try (Server s = new Server((r, i) -> Reply.bytes(200, "text/event-stream", sse.getBytes(StandardCharsets.UTF_8)))) {
            List<ChatCompletionChunk> seen = new ArrayList<>();
            GenerationFailedException e = assertThrows(GenerationFailedException.class, () -> {
                for (ChatCompletionChunk ch : Support.client(s).chat().completions().stream(chat())) {
                    seen.add(ch);
                }
            });
            assertNull(e.status());
            assertEquals(1, seen.size());
        }
    }

    @Test
    void messagesAndResponses() {
        try (Server s = new Server((r, i) -> Reply.of(r.path.equals("/v1/messages")
                ? (r.text().contains("\"stream\":true") ? "messages_stream" : "messages_create") : "responses_create"))) {
            VberClient c = Support.client(s);
            Message m = c.messages().create(MessageParams.of("dev-chat", 64).message("user", "hi"));
            assertEquals("message", m.type());
            assertFalse(m.text().isEmpty());
            assertEquals(m.meta().cost(), m.usage().get("cost"));
            List<String> types = new ArrayList<>();
            try (Stream<StreamEvent> st = c.messages().stream(MessageParams.of("dev-chat", 64).message("user", "hi"))) {
                for (StreamEvent ev : st) {
                    types.add(ev.type());
                }
            }
            assertEquals("message_start", types.get(0));
            assertEquals("message_stop", types.get(types.size() - 1));
            Response resp = c.responses().create(ResponseParams.of("dev-chat", "hi"));
            assertEquals("completed", resp.status());
            assertFalse(resp.outputText().isEmpty());
        }
    }

    @Test
    void quotesSendDryRun() {
        try (Server s = new Server((r, i) -> Reply.of("chat_quote"))) {
            VberClient c = Support.client(s);
            Quote q = c.chat().completions().quote(chat());
            assertEquals("quote", q.object());
            c.tasks().quote(TaskCreateParams.of("v", Map.of("prompt", "x")));
            c.images().quote(ImageGenerateParams.of("i", "x"));
            c.embeddings().quote(EmbeddingParams.of("e", "x"));
            c.audio().speech().quote(SpeechParams.of("s", "x", "v"));
            c.videos().quote(VideoCreateParams.of("v").prompt("x"));
            c.messages().quote(MessageParams.of("dev-chat", 8).message("user", "x"));
            c.responses().quote(ResponseParams.of("dev-chat", "x"));
            List<String> paths = new ArrayList<>();
            for (Support.Req r : s.calls) {
                paths.add(r.path);
                assertEquals(true, r.json().get("dry_run"));
            }
            assertEquals(List.of("/v1/chat/completions", "/v1/tasks", "/v1/images/generations", "/v1/embeddings", "/v1/audio/speech", "/v1/videos", "/v1/messages", "/v1/responses"), paths);
        }
    }

    @Test
    void quoteStatesChargeBasisAndMaxCostEstimate() {
        try (Server s = new Server((r, i) -> Reply.of(r.path.equals("/v1/tasks") ? "task_quote" : "chat_quote"))) {
            VberClient c = Support.client(s);
            Quote q = c.tasks().quote(TaskCreateParams.of("v", Map.of("prompt", "x")).maxCostEstimate("5.0000"));
            assertEquals("5.0000", s.call(0).json().get("max_cost_estimate"));
            assertEquals(true, s.call(0).json().get("dry_run"));
            assertEquals("actual_usage", q.chargeBasis());
            assertEquals("5.0000", q.maxCostEstimate());
            assertNull(c.chat().completions().quote(chat()).maxCostEstimate());
        }
    }

    @Test
    void maxCostEstimateReachesEveryBillableCall() {
        Map<String, String> names = Map.of("/v1/audio/speech", "speech", "/v1/audio/transcriptions", "transcription", "/v1/embeddings", "embeddings",
                "/v1/tasks", "task_create", "/v1/videos", "video_create", "/v1/responses", "responses_create", "/v1/messages", "messages_create");
        try (Server s = new Server((r, i) -> Reply.of(r.path.equals("/v1/chat/completions") ? (r.text().contains("\"stream\":true") ? "chat_stream" : "chat_completion")
                : names.getOrDefault(r.path, "image_generation")))) {
            VberClient c = Support.client(s);
            String cap = "0.5000";
            FileInput png = new FileInput(new byte[] {1}, "a.png", "image/png");
            c.chat().completions().create(chat().maxCostEstimate(cap));
            try (ChatCompletionStream st = c.chat().completions().stream(chat().maxCostEstimate(cap))) {
                st.finalCompletion();
            }
            c.embeddings().create(EmbeddingParams.of("e", "x").maxCostEstimate(cap));
            c.images().generate(ImageGenerateParams.of("i", "x").maxCostEstimate(cap));
            c.images().edit(ImageEditParams.of("i", "x").image("https://example.com/a.png").maxCostEstimate(cap));
            c.images().edit(ImageEditParams.of("i", "x").image(png).maxCostEstimate(cap));
            c.audio().speech().create(SpeechParams.of("s", "x", "v").maxCostEstimate(cap)).bytes();
            c.audio().transcriptions().create(TranscriptionParams.of("t", new FileInput(new byte[] {1}, "a.wav", null)).maxCostEstimate(cap));
            c.tasks().create(TaskCreateParams.of("v", Map.of("prompt", "x")).maxCostEstimate(cap));
            c.videos().create(VideoCreateParams.of("v").prompt("x").maxCostEstimate(cap));
            c.videos().create(VideoCreateParams.of("v").prompt("x").inputReference(png).maxCostEstimate(cap));
            c.messages().create(MessageParams.of("m", 8).message("user", "x").maxCostEstimate(cap));
            c.responses().create(ResponseParams.of("m", "x").maxCostEstimate(cap));
            assertEquals(13, s.calls.size());
            for (Support.Req r : s.calls) {
                String ct = r.header("Content-Type");
                if (ct != null && ct.startsWith("multipart/form-data")) {
                    assertTrue(r.text().contains("name=\"max_cost_estimate\"\r\n\r\n0.5000\r\n"), r.path + " multipart");
                } else {
                    assertEquals(cap, r.json().get("max_cost_estimate"), r.path);
                }
            }
        }
    }

    @Test
    void maxCostEstimateExceededIsTypedAndNotRetried() {
        try (Server s = new Server((r, i) -> Reply.of("error_402_max_cost_estimate"))) {
            VberClient c = Support.client(s, new ArrayList<>(), b -> b.maxRetries(2));
            MaxCostEstimateExceededException e = assertThrows(MaxCostEstimateExceededException.class,
                    () -> c.images().generate(ImageGenerateParams.of("i", "x").maxCostEstimate("0.0001")));
            assertTrue(e instanceof BillingException);
            assertEquals(402, e.status());
            assertEquals("max_cost_estimate_exceeded", e.code());
            assertEquals("max_cost_estimate", e.param());
            assertEquals(1, s.calls.size());
        }
    }

    @Test
    void embeddingsImagesEdit() {
        try (Server s = new Server((r, i) -> Reply.of(r.path.equals("/v1/embeddings") ? "embeddings" : "image_generation"))) {
            VberClient c = Support.client(s);
            EmbeddingsResponse e = c.embeddings().create(EmbeddingParams.of("dev-embedding", "fox"));
            assertTrue(e.data().get(0).embedding() instanceof List);
            ImagesResponse img = c.images().generate(ImageGenerateParams.of("seedream-4-0", "fox").size("1024x1024"));
            assertEquals(img.meta().cost(), img.cost());
            c.images().edit(ImageEditParams.of("m", "p").image("https://example.com/a.png"));
            assertEquals("https://example.com/a.png", s.call(2).json().get("image"));
            c.images().edit(ImageEditParams.of("m", "p").n(2).image(List.of(new FileInput(new byte[] {1}, "a.png", "image/png"), new FileInput(new byte[] {2}, null, null)))
                    .mask(new FileInput(new byte[] {3}, "m.png", null)));
            String body = s.call(3).text();
            assertTrue(s.call(3).header("Content-Type").startsWith("multipart/form-data; boundary="));
            assertEquals(2, body.split("name=\"image\"", -1).length - 1);
            assertTrue(body.contains("name=\"mask\""));
            assertTrue(body.contains("name=\"n\"\r\n\r\n2"));
        }
    }

    @Test
    void speechAndTranscription() {
        try (Server s = new Server((r, i) -> Reply.of(r.path.equals("/v1/audio/speech") ? "speech" : "transcription"))) {
            VberClient c = Support.client(s);
            BinaryResponse audio = c.audio().speech().create(SpeechParams.of("s", "Hello", "v"));
            assertEquals("audio/mpeg", audio.contentType());
            assertEquals("0.0012", audio.meta().cost());
            assertEquals("ID3", new String(audio.bytes(), 0, 3, StandardCharsets.US_ASCII));
            TranscriptionResponse tr = c.audio().transcriptions().create(TranscriptionParams.of("t", new FileInput("RIFF".getBytes(StandardCharsets.US_ASCII), "a.wav", null)).language("en"));
            assertEquals("Red foxes hunt by sound.", tr.text());
            assertTrue(s.call(1).text().contains("filename=\"a.wav\""));
            assertTrue(s.call(1).text().contains("name=\"language\""));
        }
    }

    @Test
    void tasksCreateListCancel() {
        Map<String, Object> list = Support.body("task_list");
        try (Server s = new Server((r, i) -> {
            if (r.method.equals("POST") && r.path.equals("/v1/tasks")) {
                return Reply.of("task_create_wait");
            }
            if (r.path.endsWith("/cancel")) {
                return Reply.of("task_cancel");
            }
            if (r.query != null && r.query.contains("cursor=")) {
                Map<String, Object> page = new LinkedHashMap<>(list);
                page.put("data", List.of(((List<?>) list.get("data")).get(0)));
                page.put("next_cursor", null);
                return Reply.json(200, page);
            }
            return Reply.of("task_list");
        })) {
            VberClient c = Support.client(s);
            Task t = c.tasks().create(TaskCreateParams.of("seedance-1-0-pro-fast", Map.of("prompt", "x")), RequestOptions.builder().wait(Duration.ofSeconds(90)).build());
            assertEquals("wait=60", s.call(0).header("Prefer"));
            assertTrue(t.isTerminal());
            assertEquals(t.cost(), t.meta().cost());
            Page<Task> page = c.tasks().list(new TaskListParams().limit(2).status("succeeded"));
            assertEquals(2, page.data().size());
            assertTrue(page.hasNextPage());
            int n = 0;
            for (Task ignored : page) {
                n++;
            }
            assertEquals(3, n);
            assertTrue(s.call(2).query.contains("cursor=" + list.get("next_cursor")));
            assertTrue(s.call(2).query.contains("status=succeeded"));
            Task canceled = c.tasks().cancel("task_1");
            assertEquals("task", canceled.object());
            assertEquals("/v1/tasks/task_1/cancel", s.call(3).path);
            assertEquals("POST", s.call(3).method);
            assertEquals("canceled", canceled.status());
            assertEquals("0.0000", canceled.cost());
            assertNull(canceled.startedAt());
            assertNull(canceled.queuePosition());
        }
        try (Server s = new Server((r, i) -> Reply.of("error_409_not_cancellable"))) {
            VberClient c = Support.client(s);
            TaskNotCancellableException e = assertThrows(TaskNotCancellableException.class, () -> c.tasks().cancel("task_1"));
            assertTrue(e.getMessage().contains("task_not_cancellable: This task has already started or finished and can no longer be canceled."), e.getMessage());
            assertThrows(TaskNotCancellableException.class, () -> c.videos().delete("task_1"));
        }
    }

    @Test
    void queuedTaskAndOnUpdate() {
        Map<String, Object> queued = Support.body("task_queued");
        Map<String, Object> done = Support.body("task_succeeded");
        Task q = Json.MAPPER.convertValue(queued, Task.class);
        assertEquals("queued", q.status());
        assertEquals(1, q.queuePosition());
        assertNotNull(q.queuedAt());
        assertNull(q.startedAt());
        assertTrue(q.isCancellable());
        assertFalse(q.isTerminal());
        assertFalse(Json.MAPPER.convertValue(done, Task.class).isCancellable());
        Map<String, Object> third = new LinkedHashMap<>(queued);
        third.put("queue_position", 3);
        Map<String, Object> second = new LinkedHashMap<>(queued);
        second.put("queue_position", 2);
        Map<String, Object> processing = new LinkedHashMap<>(queued);
        processing.put("status", "processing");
        processing.put("queue_position", null);
        processing.put("started_at", ((Number) queued.get("created_at")).longValue() + 5);
        List<Map<String, Object>> states = List.of(third, second, queued, processing, done);
        List<String> seen = new ArrayList<>();
        try (Server s = new Server((r, i) -> Reply.json(200, states.get(Math.min(i, states.size() - 1))))) {
            Task t = Support.client(s, new ArrayList<>(), b -> b).tasks().await("task_x", WaitOptions.defaults().pollInterval(Duration.ofMillis(5))
                    .onUpdate(u -> seen.add(u.status() + ":" + (u.queuePosition() == null ? "-" : u.queuePosition()))));
            assertEquals("succeeded", t.status());
        }
        assertEquals(List.of("queued:3", "queued:2", "queued:1", "processing:-", "succeeded:-"), seen);

        // run(): a task that never left the queue fails with queue_timeout and is not charged.
        Map<String, Object> timedOut = new LinkedHashMap<>(queued);
        timedOut.put("status", "failed");
        timedOut.put("queue_position", null);
        timedOut.put("cost", "0.0000");
        timedOut.put("error", Map.of("type", "rate_limit_error", "code", "queue_timeout",
                "message", "The task waited in the queue longer than the maximum queue time and was not started. Nothing was charged."));
        List<String> runSeen = new ArrayList<>();
        try (Server s = new Server((r, i) -> Reply.json(200, i == 0 ? queued : timedOut))) {
            TaskFailedException e = assertThrows(TaskFailedException.class, () -> Support.client(s, new ArrayList<>(), b -> b).tasks()
                    .run(TaskCreateParams.of("v", Map.of()), WaitOptions.defaults().pollInterval(Duration.ofMillis(5)).onUpdate(u -> runSeen.add(u.status()))));
            assertEquals("queue_timeout", e.code());
            assertEquals("0.0000", e.task().cost());
        }
        assertEquals(List.of("queued", "failed"), runSeen);
    }

    @Test
    void awaitPollsAndRunFails() {
        Map<String, Object> queued = Support.body("task_create");
        Map<String, Object> done = Support.body("task_succeeded");
        List<Duration> sleeps = new ArrayList<>();
        try (Server s = new Server((r, i) -> Reply.json(200, i < 2 ? queued : done))) {
            Task t = Support.client(s, sleeps, b -> b).tasks().await((String) queued.get("id"), WaitOptions.defaults().pollInterval(Duration.ofMillis(10)));
            assertEquals("succeeded", t.status());
            assertEquals(3, s.calls.size());
            assertEquals(2, sleeps.size());
            // The quote stays beside the charge once the task is terminal; no max_cost_estimate was set.
            // It is an estimate, not a cap, so the charge may differ from it.
            assertNotNull(t.cost());
            assertNotNull(t.costEstimate());
            assertNull(t.maxCostEstimate());
        }
        Map<String, Object> capped = new LinkedHashMap<>(done);
        capped.put("max_cost_estimate", "0.5000");
        try (Server s = new Server((r, i) -> Reply.json(200, capped))) {
            assertEquals("0.5000", Support.client(s).tasks().retrieve("task_1").maxCostEstimate());
        }
        Map<String, Object> failed = new LinkedHashMap<>(done);
        failed.put("status", "failed");
        failed.put("output", null);
        failed.put("cost", "0.0000");
        failed.put("error", Map.of("type", "api_error", "code", "generation_failed", "message", "Generation failed."));
        try (Server s = new Server((r, i) -> Reply.json(200, failed))) {
            TaskFailedException e = assertThrows(TaskFailedException.class, () -> Support.client(s).tasks().run(TaskCreateParams.of("v", Map.of()), null));
            assertEquals("generation_failed", e.code());
            assertEquals("0.0000", e.task().cost());
            assertTrue(s.call(0).header("Prefer").matches("wait=\\d+"));
        }
        Map<String, Object> waiting = Support.body("task_queued");
        try (Server s = new Server((r, i) -> Reply.json(200, waiting))) {
            Task q = Json.MAPPER.convertValue(waiting, Task.class);
            WaitTimeoutException e = assertThrows(WaitTimeoutException.class,
                    () -> VberClient.builder().apiKey("k").baseUrl(s.url()).build().tasks().await(q, WaitOptions.defaults().maxWait(Duration.ofMillis(60)).pollInterval(Duration.ofMillis(20))));
            assertEquals(waiting.get("id"), e.task().id());
            assertTrue(e.getMessage().contains("still queued (position 1)"), e.getMessage());
        }
    }

    @Test
    void downloadsNeverSendTheKey(@TempDir Path dir) throws Exception {
        Map<String, Object> redirect = Support.fixture("video_content");
        try (Server cdn = new Server((r, i) -> Reply.bytes(200, "video/mp4", "\0\0\0\u0018ftypmp42".getBytes(StandardCharsets.ISO_8859_1)));
             Server api = new Server((r, i) -> Reply.of(redirect).header("Location", "http://127.0.0.1:" + 0 + "/x"))) {
            Map<String, Object> out = new LinkedHashMap<>(Support.body("task_succeeded"));
            out.put("output", Map.of("video_url", cdn.url() + "/v.mp4", "thumbnail_url", cdn.url() + "/t.jpg"));
            Task done = Json.MAPPER.convertValue(out, Task.class);
            assertEquals(List.of(cdn.url() + "/v.mp4", cdn.url() + "/t.jpg"), done.outputUrls());
            // One file under two names is one result.
            Task twice = Json.MAPPER.convertValue(Map.of("output", Map.of("thumbnail_url", "https://c/f.jpg", "last_frame_url", "https://c/f.jpg",
                    "image_url", "https://c/1.png", "image_urls", List.of("https://c/1.png", "https://c/2.png"))), Task.class);
            assertEquals(List.of("https://c/1.png", "https://c/2.png", "https://c/f.jpg"), twice.outputUrls());
            VberClient c = Support.client(api, new ArrayList<>(), b -> b.header("X-Secret", "s"));
            assertEquals(12, c.tasks().downloadTo(done, dir.resolve("o.mp4")));
            assertEquals("ftyp", new String(Files.readAllBytes(dir.resolve("o.mp4")), 4, 4, StandardCharsets.US_ASCII));
            assertNull(cdn.call(0).header("Authorization"));
            assertNull(cdn.call(0).header("X-Secret"));
            Map<String, Object> failed = new LinkedHashMap<>(out);
            failed.put("status", "failed");
            assertThrows(VberException.class, () -> c.tasks().download(Json.MAPPER.convertValue(failed, Task.class), 0));
        }
        try (Server cdn = new Server((r, i) -> Reply.bytes(200, "image/jpeg", new byte[] {1, 2, 3}))) {
            try (Server api = new Server((r, i) -> Reply.json(302, Map.of()).header("Location", cdn.url() + "/t.jpg"))) {
                BinaryResponse v = Support.client(api).videos().downloadContent("task_1", "thumbnail");
                assertEquals("variant=thumbnail", api.call(0).query);
                assertTrue(api.call(0).header("Authorization").startsWith("Bearer "));
                assertNull(cdn.call(0).header("Authorization"));
                assertEquals(3, v.bytes().length);
            }
        }
    }

    @Test
    void videosCreateListDelete() {
        try (Server s = new Server((r, i) -> r.method.equals("DELETE") ? Reply.json(200, Map.of("id", "task_1", "object", "video.deleted", "deleted", true))
                : Reply.of(r.method.equals("GET") ? "video_list" : "video_create"))) {
            VberClient c = Support.client(s);
            Video v = c.videos().create(VideoCreateParams.of("m").prompt("fox").seconds("4"), RequestOptions.builder().wait(Duration.ofSeconds(10)).build());
            assertEquals("video", v.object());
            assertEquals("wait=10", s.call(0).header("Prefer"));
            assertEquals("video", c.videos().list(new VideoListParams().limit(1)).data().get(0).object());
            assertTrue(c.videos().delete("task_1").deleted());
            c.videos().create(VideoCreateParams.of("m").prompt("p").inputReference(new FileInput("png".getBytes(StandardCharsets.US_ASCII), "ref.png", "image/png")));
            assertTrue(s.call(3).text().contains("name=\"input_reference\"; filename=\"ref.png\""));
        }
    }

    @Test
    void filesUpload() {
        Map<String, Object> created = new LinkedHashMap<>(Support.body("file_create"));
        try (Server storage = new Server((r, i) -> Reply.json(200, Map.of()))) {
            Map<String, Object> upload = new LinkedHashMap<>(castMap(created.get("upload")));
            String url = storage.url() + "/up/x.png?X-Amz-Credential=vber%2F20261214%2Fus-east-1&X-Amz-Signature=abc";
            upload.put("url", url);
            upload.put("headers", Map.of("Content-Type", "image/png", "Content-Length", "9", "Host", "ignored.example"));
            created.put("upload", upload);
            try (Server api = new Server((r, i) -> {
                if (r.method.equals("POST")) {
                    return Reply.json(200, created);
                }
                Map<String, Object> cur = new LinkedHashMap<>(created);
                cur.remove("upload");
                cur.put("status", i < 2 ? "pending" : "ready");
                cur.put("url", i < 2 ? null : "http://api.test/v1/files/x");
                return Reply.json(200, cur);
            })) {
                FileObject f = Support.client(api).files().upload(new FileInput("hello png".getBytes(StandardCharsets.US_ASCII), "fox.png", "image/png"));
                assertEquals("ready", f.status());
                Map<String, Object> reg = api.call(0).json();
                assertEquals(9, reg.get("size"));
                assertEquals(64, ((String) reg.get("sha256")).length());
                Support.Req put = storage.call(0);
                assertEquals("PUT", put.method);
                assertNull(put.header("Authorization"));
                assertEquals("hello png", put.text());
                assertEquals("/up/x.png", put.path);
                assertEquals("X-Amz-Credential=vber%2F20261214%2Fus-east-1&X-Amz-Signature=abc", put.query);
            }
        }
    }

    @Test
    void filesUploadRejected() {
        Map<String, Object> created = new LinkedHashMap<>(Support.body("file_create"));
        try (Server storage = new Server((r, i) -> Reply.json(200, Map.of()))) {
            Map<String, Object> upload = new LinkedHashMap<>(castMap(created.get("upload")));
            upload.put("url", storage.url() + "/up");
            created.put("upload", upload);
            try (Server api = new Server((r, i) -> {
                Map<String, Object> cur = new LinkedHashMap<>(created);
                if (!r.method.equals("POST")) {
                    cur.put("status", "rejected");
                }
                return Reply.json(200, cur);
            })) {
                assertThrows(FileRejectedException.class, () -> Support.client(api).files().upload(new FileInput(new byte[] {1}, "x.png", "image/png")));
            }
        }
    }

    @Test
    void perCallOptionsReachEveryCall() {
        try (Server s = new Server((r, i) -> {
            if ("slow".equals(r.header("X-Case"))) {
                Thread.sleep(400);
            }
            switch (r.path) {
                case "/v1/messages": return Reply.of(r.text().contains("\"stream\":true") ? "messages_stream" : r.text().contains("\"dry_run\":true") ? "chat_quote" : "messages_create");
                case "/v1/responses": return Reply.of(r.text().contains("\"dry_run\":true") ? "chat_quote" : "responses_create");
                case "/v1/models": return Reply.of("models_list");
                case "/v1/videos/task_1": return Reply.of("video_create");
                default: return Reply.of("task_cancel");
            }
        })) {
            VberClient c = Support.client(s);
            RequestOptions o = RequestOptions.builder().idempotencyKey("order-42").header("X-Case", "fast").build();
            c.messages().create(MessageParams.of("dev-chat", 8).message("user", "x"), o);
            c.responses().create(ResponseParams.of("dev-chat", "x"), o);
            c.responses().quote(ResponseParams.of("dev-chat", "x"), o);
            c.tasks().cancel("task_1", o);
            try (Stream<StreamEvent> st = c.messages().stream(MessageParams.of("dev-chat", 8).message("user", "x"), o)) {
                assertEquals("message_start", st.iterator().next().type());
            }
            for (int i = 0; i < 5; i++) {
                assertEquals("order-42", s.call(i).header("Idempotency-Key"), s.call(i).path);
                assertEquals("fast", s.call(i).header("X-Case"));
            }
            assertEquals("/v1/tasks/task_1/cancel", s.call(3).path);
            assertEquals(true, s.call(2).json().get("dry_run"));
            c.videos().retrieve("task_1", o);
            assertEquals("fast", s.call(5).header("X-Case"));
            assertNull(s.call(5).header("Idempotency-Key"));
            c.models().list(new ModelListParams().modality("video"));
            assertEquals("modality=video", s.call(6).query);
            RequestOptions slow = RequestOptions.builder().timeout(Duration.ofMillis(100)).header("X-Case", "slow").build();
            assertThrows(ApiTimeoutException.class, () -> c.messages().create(MessageParams.of("dev-chat", 8).message("user", "x"), slow));
            assertThrows(ApiTimeoutException.class, () -> c.videos().retrieve("task_1", slow));
        }
    }

    @Test
    void failedTransfersNameOnlyStatusAndHost() {
        String xml = "<?xml version=\"1.0\"?><Error><Code>AccessDenied</Code><BucketName>vber-results-prod</BucketName><Key>acct_1/task_1/v.mp4</Key></Error>";
        try (Server cdn = new Server((r, i) -> Reply.bytes(r.path.equals("/gone.mp4") ? 404 : 403, "application/xml", xml.getBytes(StandardCharsets.UTF_8)));
             Server api = new Server((r, i) -> Reply.json(500, Map.of()))) {
            Map<String, Object> out = new LinkedHashMap<>(Support.body("task_succeeded"));
            out.put("output", Map.of("video_url", cdn.url() + "/v.mp4", "thumbnail_url", cdn.url() + "/gone.mp4"));
            Task done = Json.MAPPER.convertValue(out, Task.class);
            VberClient c = Support.client(api); // the CDN is another origin than the API
            PermissionDeniedException e = assertThrows(PermissionDeniedException.class,
                    () -> c.tasks().download(done, 0, RequestOptions.builder().header("X-Secret", "s").build()));
            assertEquals(Integer.valueOf(403), e.status());
            assertEquals("403 could not download the file: HTTP 403 from " + cdn.url().replaceFirst("^http://", ""), e.getMessage());
            assertNull(e.body());
            assertNull(e.code());
            assertNull(cdn.call(0).header("X-Secret"));
            assertNull(cdn.call(0).header("Authorization"));
            NotFoundException nf = assertThrows(NotFoundException.class, () -> c.tasks().download(done, 1));
            assertEquals("404 could not download the file: HTTP 404 from " + cdn.url().replaceFirst("^http://", ""), nf.getMessage());
            assertFalse(nf.getMessage().contains("vber-results-prod"));
        }
        try (Server storage = new Server((r, i) -> Reply.bytes(403, "application/xml", xml.getBytes(StandardCharsets.UTF_8)))) {
            Map<String, Object> created = new LinkedHashMap<>(Support.body("file_create"));
            Map<String, Object> upload = new LinkedHashMap<>(castMap(created.get("upload")));
            upload.put("url", storage.url() + "/up/x.png?X-Amz-Signature=abc");
            created.put("upload", upload);
            try (Server api = new Server((r, i) -> Reply.json(200, created))) {
                PermissionDeniedException e = assertThrows(PermissionDeniedException.class,
                        () -> Support.client(api).files().upload(FileInput.of(new byte[] {1, 2}, "x.png", null), RequestOptions.builder().idempotencyKey("file-1").build()));
                assertEquals("403 could not upload the file: HTTP 403 to " + storage.url().replaceFirst("^http://", ""), e.getMessage());
                assertNull(e.body());
                assertEquals("file-1", api.call(0).header("Idempotency-Key"));
                assertEquals("image/png", api.call(0).json().get("content_type"));
            }
        }
    }

    @Test
    void unknownFieldsStayReachable() {
        Map<String, Object> raw = new LinkedHashMap<>(Support.body("task_succeeded"));
        raw.put("brand_new", 1);
        Task t = Json.MAPPER.convertValue(raw, Task.class);
        assertEquals(1, t.get("brand_new"));
    }

    @SuppressWarnings("unchecked")
    private static Map<String, Object> castMap(Object o) {
        return (Map<String, Object>) o;
    }
}
