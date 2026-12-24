package ai.vber.sdk.resources;

import ai.vber.sdk.BinaryResponse;
import ai.vber.sdk.ChatCompletionStream;
import ai.vber.sdk.FileInput;
import ai.vber.sdk.Page;
import ai.vber.sdk.RequestOptions;
import ai.vber.sdk.ResponseMeta;
import ai.vber.sdk.Stream;
import ai.vber.sdk.errors.ApiException;
import ai.vber.sdk.errors.DownloadException;
import ai.vber.sdk.errors.FileRejectedException;
import ai.vber.sdk.errors.NotFoundException;
import ai.vber.sdk.errors.TaskFailedException;
import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.errors.WaitTimeoutException;
import ai.vber.sdk.internal.Errors;
import ai.vber.sdk.internal.HttpCore;
import ai.vber.sdk.internal.HttpCore.Call;
import ai.vber.sdk.internal.Json;
import ai.vber.sdk.internal.Multipart;
import ai.vber.sdk.models.Account;
import ai.vber.sdk.models.ChatCompletion;
import ai.vber.sdk.models.EmbeddingsResponse;
import ai.vber.sdk.models.FileDeleted;
import ai.vber.sdk.models.FileList;
import ai.vber.sdk.models.FileObject;
import ai.vber.sdk.models.FileUsage;
import ai.vber.sdk.models.ImagesResponse;
import ai.vber.sdk.models.Message;
import ai.vber.sdk.models.ModelDetail;
import ai.vber.sdk.models.ModelList;
import ai.vber.sdk.models.OutputFile;
import ai.vber.sdk.models.Quote;
import ai.vber.sdk.models.Response;
import ai.vber.sdk.models.SavedFile;
import ai.vber.sdk.models.StreamEvent;
import ai.vber.sdk.models.Task;
import ai.vber.sdk.models.TaskList;
import ai.vber.sdk.models.TranscriptionResponse;
import ai.vber.sdk.models.Video;
import ai.vber.sdk.models.VideoDeleted;
import ai.vber.sdk.models.VideoList;
import ai.vber.sdk.params.ChatCompletionParams;
import ai.vber.sdk.params.EmbeddingParams;
import ai.vber.sdk.params.FileCreateParams;
import ai.vber.sdk.params.FileListParams;
import ai.vber.sdk.params.FileUpdateParams;
import ai.vber.sdk.params.FileUploadParams;
import ai.vber.sdk.params.ImageEditParams;
import ai.vber.sdk.params.ImageGenerateParams;
import ai.vber.sdk.params.MessageParams;
import ai.vber.sdk.params.ModelListParams;
import ai.vber.sdk.params.Params;
import ai.vber.sdk.params.ResponseParams;
import ai.vber.sdk.params.SpeechParams;
import ai.vber.sdk.params.TaskCreateParams;
import ai.vber.sdk.params.TaskListParams;
import ai.vber.sdk.params.TranscriptionParams;
import ai.vber.sdk.params.VideoCreateParams;
import ai.vber.sdk.params.VideoListParams;
import java.io.IOException;
import java.net.URI;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.function.Function;

/** The API resources. Obtain them from {@code VberClient}. */
public final class Resources {
    private Resources() {
    }

    abstract static class Base {
        final HttpCore http;

        Base(HttpCore http) {
            this.http = http;
        }

        Quote quote(String path, Params<?> p, RequestOptions o) {
            Map<String, Object> body = p.toMap();
            body.remove("stream");
            body.put("dry_run", true);
            return http.json(Call.post(path, body), o, Quote.class);
        }

        <T> Stream<T> events(String path, Params<?> p, RequestOptions o, Class<T> type) {
            Map<String, Object> body = p.toMap();
            body.put("stream", true);
            HttpCore.Result r = http.send(Call.post(path, body).header("Accept", "text/event-stream").stream(), o);
            return new Stream<>(r.response.body(), type, r.meta);
        }

        static Map<String, Object> body(Params<?> p) {
            Map<String, Object> b = p.toMap();
            b.remove("stream");
            b.remove("dry_run");
            return b;
        }

        /** The most redirects a result download follows. */
        static final int MAX_REDIRECTS = 5;

        /**
         * Fetches a result file without the API key or default headers, following its redirects
         * (at most {@link #MAX_REDIRECTS}, never from https to http); a failure is judged on the URL
         * that answered.
         */
        BinaryResponse download(String url, RequestOptions o) {
            URI u = URI.create(url);
            for (int hop = 0; ; hop++) {
                String scheme = String.valueOf(u.getScheme()).toLowerCase(Locale.ROOT);
                if (!"https".equals(scheme) && !"http".equals(scheme)) {
                    throw new VberException("refusing to download " + u);
                }
                HttpCore.Result r = http.send(Call.get(u.toString()).external().redirectOk().stream(), external(o));
                int status = r.meta.status();
                if (status < 300 || status >= 400) {
                    return new BinaryResponse(r.response.body(), r.response.headers().firstValue("content-type").orElse(null), r.meta);
                }
                String location = r.response.headers().firstValue("location").orElse(null);
                if (location == null) {
                    throw Errors.transfer(false, status, HttpCore.shownHost(u), r.meta.headers());
                }
                if (hop >= MAX_REDIRECTS) {
                    throw new VberException("too many redirects downloading the file from " + HttpCore.shownHost(u));
                }
                URI next = u.resolve(location.trim());
                if ("https".equals(scheme) && "http".equalsIgnoreCase(next.getScheme())) {
                    throw new VberException("refusing a redirect from https to http downloading the file from " + HttpCore.shownHost(u));
                }
                u = next;
            }
        }

        /**
         * Asks the API for a content redirect and downloads its target: the API call carries the key
         * and the options, the file host only their timeout and maxRetries. An answer that is not a
         * redirect throws what {@code missing} makes of it.
         */
        BinaryResponse redirected(Call c, RequestOptions o, Function<ResponseMeta, VberException> missing) {
            HttpCore.Result r = http.send(c.redirectOk(), o);
            String location = r.response.headers().firstValue("location").orElse(null);
            if (location == null) {
                throw missing.apply(r.meta);
            }
            return download(URI.create(http.baseUrl() + "/").resolve(location).toString(), o);
        }

        /** Only the timeout and retries of per-call options reach a CDN or storage host (no headers, no key). */
        static RequestOptions external(RequestOptions o) {
            RequestOptions.Builder b = RequestOptions.builder();
            if (o != null && o.maxRetries() != null) {
                b.maxRetries(o.maxRetries());
            }
            if (o != null && o.timeout() != null) {
                b.timeout(o.timeout());
            }
            return b.build();
        }
    }

    /** The model catalogue (public prices anonymously, your account's prices with a key). */
    public static final class Models extends Base {
        public Models(HttpCore http) { super(http); }

        public ModelList list() { return list(new ModelListParams(), RequestOptions.NONE); }

        public ModelList list(ModelListParams p) { return list(p, RequestOptions.NONE); }

        public ModelList list(ModelListParams p, RequestOptions o) {
            Call c = Call.get("/v1/models");
            p.toMap().forEach(c::query);
            return http.json(c, o, ModelList.class);
        }

        public ModelDetail retrieve(String id) { return retrieve(id, null, RequestOptions.NONE); }

        public ModelDetail retrieve(String id, String locale, RequestOptions o) {
            return http.json(Call.get("/v1/models/" + HttpCore.pathId(id)).query("locale", locale), o, ModelDetail.class);
        }
    }

    /** /v1/chat/completions. */
    public static final class ChatCompletions extends Base {
        public ChatCompletions(HttpCore http) { super(http); }

        public ChatCompletion create(ChatCompletionParams p) { return create(p, RequestOptions.NONE); }

        public ChatCompletion create(ChatCompletionParams p, RequestOptions o) {
            return http.json(Call.post("/v1/chat/completions", body(p)), o, ChatCompletion.class);
        }

        /** Streams the completion; close it (try-with-resources). */
        public ChatCompletionStream stream(ChatCompletionParams p) { return stream(p, RequestOptions.NONE); }

        public ChatCompletionStream stream(ChatCompletionParams p, RequestOptions o) {
            Map<String, Object> b = body(p);
            b.put("stream", true);
            HttpCore.Result r = http.send(Call.post("/v1/chat/completions", b).header("Accept", "text/event-stream").stream(), o);
            return new ChatCompletionStream(r.response.body(), r.meta);
        }

        /** Prices the request (dry_run) without running or charging it. */
        public Quote quote(ChatCompletionParams p) { return quote("/v1/chat/completions", p, RequestOptions.NONE); }

        public Quote quote(ChatCompletionParams p, RequestOptions o) { return quote("/v1/chat/completions", p, o); }
    }

    /** Chat endpoints. */
    public static final class Chat {
        private final ChatCompletions completions;

        public Chat(HttpCore http) { this.completions = new ChatCompletions(http); }

        public ChatCompletions completions() { return completions; }
    }

    /** /v1/embeddings. */
    public static final class Embeddings extends Base {
        public Embeddings(HttpCore http) { super(http); }

        public EmbeddingsResponse create(EmbeddingParams p) { return create(p, RequestOptions.NONE); }

        public EmbeddingsResponse create(EmbeddingParams p, RequestOptions o) {
            return http.json(Call.post("/v1/embeddings", body(p)), o, EmbeddingsResponse.class);
        }

        public Quote quote(EmbeddingParams p) { return quote("/v1/embeddings", p, RequestOptions.NONE); }

        public Quote quote(EmbeddingParams p, RequestOptions o) { return quote("/v1/embeddings", p, o); }
    }

    /** Image generation and editing. */
    public static final class Images extends Base {
        public Images(HttpCore http) { super(http); }

        public ImagesResponse generate(ImageGenerateParams p) { return generate(p, RequestOptions.NONE); }

        public ImagesResponse generate(ImageGenerateParams p, RequestOptions o) {
            return http.json(Call.post("/v1/images/generations", body(p)), o, ImagesResponse.class);
        }

        public Quote quote(ImageGenerateParams p) { return quote("/v1/images/generations", p, RequestOptions.NONE); }

        public Quote quote(ImageGenerateParams p, RequestOptions o) { return quote("/v1/images/generations", p, o); }

        /** URL inputs go as JSON; FileInput inputs as multipart. */
        public ImagesResponse edit(ImageEditParams p) { return edit(p, RequestOptions.NONE); }

        public ImagesResponse edit(ImageEditParams p, RequestOptions o) {
            Map<String, Object> b = body(p);
            List<FileInput> images = files(b.get("image"));
            List<FileInput> mask = files(b.get("mask"));
            if (images.isEmpty() && mask.isEmpty()) {
                return http.json(Call.post("/v1/images/edits", b), o, ImagesResponse.class);
            }
            b.remove("image");
            b.remove("mask");
            Map<String, List<FileInput>> parts = new LinkedHashMap<>();
            parts.put("image", images);
            if (!mask.isEmpty()) {
                parts.put("mask", mask);
            }
            Multipart.Body mp = Multipart.encode(b, parts);
            return http.json(Call.raw("POST", "/v1/images/edits", mp.bytes, mp.contentType), o, ImagesResponse.class);
        }

        private static List<FileInput> files(Object v) {
            List<FileInput> out = new ArrayList<>();
            if (v instanceof FileInput) {
                out.add((FileInput) v);
            } else if (v instanceof List) {
                for (Object x : (List<?>) v) {
                    if (x instanceof FileInput) {
                        out.add((FileInput) x);
                    }
                }
            }
            return out;
        }
    }

    /** /v1/audio/speech. */
    public static final class Speech extends Base {
        public Speech(HttpCore http) { super(http); }

        /** The audio; its charge is meta().cost() (X-Cost). */
        public BinaryResponse create(SpeechParams p) { return create(p, RequestOptions.NONE); }

        public BinaryResponse create(SpeechParams p, RequestOptions o) {
            HttpCore.Result r = http.send(Call.post("/v1/audio/speech", body(p)).header("Accept", "audio/*").stream(), o);
            return new BinaryResponse(r.response.body(), r.response.headers().firstValue("content-type").orElse(null), r.meta);
        }

        public Quote quote(SpeechParams p) { return quote("/v1/audio/speech", p, RequestOptions.NONE); }

        public Quote quote(SpeechParams p, RequestOptions o) { return quote("/v1/audio/speech", p, o); }
    }

    /** /v1/audio/transcriptions. */
    public static final class Transcriptions extends Base {
        public Transcriptions(HttpCore http) { super(http); }

        public TranscriptionResponse create(TranscriptionParams p) { return create(p, RequestOptions.NONE); }

        public TranscriptionResponse create(TranscriptionParams p, RequestOptions o) {
            Multipart.Body mp = multipart(p);
            return http.json(Call.raw("POST", "/v1/audio/transcriptions", mp.bytes, mp.contentType), o, TranscriptionResponse.class);
        }

        /** Plain-text formats (response_format text, srt or vtt; default text). */
        public String createText(TranscriptionParams p) { return createText(p, RequestOptions.NONE); }

        public String createText(TranscriptionParams p, RequestOptions o) {
            if (!p.toMap().containsKey("response_format")) {
                p.responseFormat("text");
            }
            Multipart.Body mp = multipart(p);
            return http.send(Call.raw("POST", "/v1/audio/transcriptions", mp.bytes, mp.contentType), o).text;
        }

        private static Multipart.Body multipart(TranscriptionParams p) {
            Map<String, Object> b = p.toMap();
            Object file = b.remove("file");
            if (!(file instanceof FileInput)) {
                throw new IllegalArgumentException("file is required");
            }
            Map<String, List<FileInput>> parts = new LinkedHashMap<>();
            parts.put("file", List.of((FileInput) file));
            return Multipart.encode(b, parts);
        }
    }

    /** Speech and transcription. */
    public static final class Audio {
        private final Speech speech;
        private final Transcriptions transcriptions;

        public Audio(HttpCore http) {
            this.speech = new Speech(http);
            this.transcriptions = new Transcriptions(http);
        }

        public Speech speech() { return speech; }

        public Transcriptions transcriptions() { return transcriptions; }
    }

    /** Polling of Tasks.await and Tasks.run. */
    public static final class WaitOptions {
        private Duration maxWait = Duration.ofMinutes(10);
        private Duration pollInterval = Duration.ofSeconds(1);
        private Duration maxPollInterval = Duration.ofSeconds(10);
        private java.util.function.Consumer<Task> onUpdate;

        public static WaitOptions defaults() { return new WaitOptions(); }

        public WaitOptions maxWait(Duration d) { this.maxWait = d; return this; }

        public WaitOptions pollInterval(Duration d) { this.pollInterval = d; return this; }

        public WaitOptions maxPollInterval(Duration d) { this.maxPollInterval = d; return this; }

        /**
         * Called with every state seen while waiting, the first one included: show {@code status()},
         * and {@code queuePosition()} while the task is queued. It runs on the waiting thread.
         */
        public WaitOptions onUpdate(java.util.function.Consumer<Task> f) { this.onUpdate = f; return this; }
    }

    /** Unified asynchronous tasks (video and long-running image or audio models). */
    public static final class Tasks extends Base {
        /** The longest pause after a poll that failed. */
        private static final Duration MAX_ERROR_DELAY = Duration.ofSeconds(30);

        /** How long polling goes on without a good answer (changed by tests only). */
        Duration pollGrace = Duration.ofMinutes(5);

        public Tasks(HttpCore http) { super(http); }

        public Task create(TaskCreateParams p) { return create(p, RequestOptions.NONE); }

        /**
         * Creates a task. It starts at once when its concurrency pool has a free slot; otherwise it is
         * accepted as queued with a queue position and starts in order. A full queue throws
         * QueueFullException (nothing created or charged). {@code RequestOptions.builder().wait(d)}
         * sends Prefer: wait=N.
         */
        public Task create(TaskCreateParams p, RequestOptions o) {
            return http.json(Call.post("/v1/tasks", body(p)), o, Task.class);
        }

        /** The amount that would be authorized (dry_run); nothing runs or is charged. */
        public Quote quote(TaskCreateParams p) { return quote("/v1/tasks", p, RequestOptions.NONE); }

        public Quote quote(TaskCreateParams p, RequestOptions o) { return quote("/v1/tasks", p, o); }

        public Task retrieve(String id) { return retrieve(id, RequestOptions.NONE); }

        public Task retrieve(String id, RequestOptions o) {
            return http.json(Call.get("/v1/tasks/" + HttpCore.pathId(id)), o, Task.class);
        }

        public Page<Task> list(TaskListParams p) { return list(p, RequestOptions.NONE); }

        /** Newest first; iterating the page walks every following page. */
        public Page<Task> list(TaskListParams p, RequestOptions o) {
            Call c = Call.get("/v1/tasks");
            p.toMap().forEach(c::query);
            TaskList res = http.json(c, o, TaskList.class);
            return new Page<>(res.data(), res.nextCursor(), cursor -> {
                TaskListParams next = new TaskListParams();
                p.toMap().forEach(next::put);
                return list(next.cursor(cursor), o);
            }, res.meta());
        }

        /**
         * Cancels a task that is still queued: it never starts, its authorized amount is released in
         * full and nothing is charged; returns the canceled task (also when it was canceled already).
         * A task that has started (processing) or finished throws TaskNotCancellableException and is
         * not affected.
         */
        public Task cancel(String id) { return cancel(id, RequestOptions.NONE); }

        public Task cancel(String id, RequestOptions o) {
            return http.json(Call.post("/v1/tasks/" + HttpCore.pathId(id) + "/cancel", Map.of()), o, Task.class);
        }

        /**
         * Polls until the task is terminal (succeeded, failed or canceled). A queued task is waited for
         * like a running one ({@code onUpdate} sees its queue position). After maxWait it throws
         * WaitTimeoutException and the task carries on (cancel it if it is no longer wanted: free while
         * queued). A poll that fails transiently does not end the wait; after 5 minutes without an answer
         * its exception is thrown. Every exception carries the task's id in {@code taskId()}.
         */
        public Task await(String id, WaitOptions w) { return await(id, w, RequestOptions.NONE); }

        /** Same; the timeout, maxRetries and headers of the options apply to every poll. */
        public Task await(String id, WaitOptions w, RequestOptions o) {
            WaitOptions opts = w == null ? WaitOptions.defaults() : w;
            return poll(id, null, opts, Instant.now().plus(opts.maxWait), o);
        }

        public Task await(Task task, WaitOptions w) { return await(task, w, RequestOptions.NONE); }

        public Task await(Task task, WaitOptions w, RequestOptions o) {
            WaitOptions opts = w == null ? WaitOptions.defaults() : w;
            return poll(task.id(), task, opts, Instant.now().plus(opts.maxWait), o);
        }

        /**
         * Creates the task and returns it once succeeded (Prefer: wait, then polling; onUpdate sees every
         * state, a queued one with its queue position). Throws TaskFailedException for failed /
         * canceled (code queue_timeout when it never started: not charged) and WaitTimeoutException
         * after maxWait, leaving the task running or queued. Once the task exists, every exception
         * carries its id in {@code taskId()}: awaiting that id resumes without paying twice.
         */
        public Task run(TaskCreateParams p, WaitOptions w) { return run(p, w, RequestOptions.NONE); }

        /** Same; the idempotency key applies to the creation, the other options to every poll as well. */
        public Task run(TaskCreateParams p, WaitOptions w, RequestOptions o) {
            WaitOptions opts = w == null ? WaitOptions.defaults() : w;
            Instant deadline = Instant.now().plus(opts.maxWait);
            long wait = Math.max(1, Math.min(60, opts.maxWait.getSeconds()));
            Task t = create(p, (o == null ? RequestOptions.NONE : o).toBuilder().wait(Duration.ofSeconds(wait)).build());
            t = poll(t.id(), t, opts, deadline, o);
            if (!"succeeded".equals(t.status())) {
                throw new TaskFailedException(t);
            }
            return t;
        }

        /**
         * Polls the task; {@code last} is its state when already known. A poll that fails transiently
         * does not end the wait until pollGrace has passed without a good answer; every exception
         * names the task. A poll that stalls is cut where the wait ends, but gets at least a
         * thirtieth of pollGrace (10 s).
         */
        private Task poll(String id, Task last, WaitOptions w, Instant deadline, RequestOptions o) {
            RequestOptions.Builder each = external(o).toBuilder();
            if (o != null) {
                o.headers().forEach(each::header);
            }
            RequestOptions options = each.build();
            Duration interval = w.pollInterval;
            Instant answered = Instant.now();
            VberException error = null;
            Task t = last;
            if (t != null && w.onUpdate != null) {
                w.onUpdate.accept(t);
            }
            while (t == null || !t.isTerminal()) {
                if (t != null || error != null) {
                    Duration left = Duration.between(Instant.now(), deadline);
                    if (left.isNegative() || left.isZero()) {
                        throw new WaitTimeoutException(t != null ? t : Json.MAPPER.convertValue(Map.of("id", id), Task.class));
                    }
                    Duration delay = interval;
                    if (error != null) {
                        Duration asked = error instanceof ApiException ? ((ApiException) error).retryAfter() : null;
                        delay = min(asked != null && asked.compareTo(delay) > 0 ? asked : delay, MAX_ERROR_DELAY);
                        delay = min(delay, Duration.between(Instant.now(), answered.plus(pollGrace)));
                    }
                    delay = min(delay, left);
                    http.sleep(delay.isNegative() ? Duration.ZERO : delay);
                    interval = Duration.ofMillis(Math.min(w.maxPollInterval.toMillis(), Math.round(interval.toMillis() * 1.5)));
                }
                try {
                    Instant giveUp = answered.plus(pollGrace);
                    Instant end = deadline.isBefore(giveUp) ? deadline : giveUp;
                    Instant floor = Instant.now().plus(pollGrace.dividedBy(30));
                    t = http.json(Call.get("/v1/tasks/" + HttpCore.pathId(id)).until(end.isBefore(floor) ? floor : end), options, Task.class);
                } catch (VberException e) {
                    e.attachTaskId(id);
                    if (!HttpCore.isTransient(e) || !Instant.now().isBefore(answered.plus(pollGrace))) {
                        throw e;
                    }
                    error = e;
                    continue;
                }
                error = null;
                answered = Instant.now();
                if (w.onUpdate != null) {
                    w.onUpdate.accept(t);
                }
            }
            return t;
        }

        private static Duration min(Duration a, Duration b) { return a.compareTo(b) <= 0 ? a : b; }

        /** A result file of a succeeded task (index into outputFiles()); the key never reaches the CDN. */
        public BinaryResponse download(Task task, int index) { return download(task, index, RequestOptions.NONE); }

        /** Same; only the timeout and maxRetries of the options apply (nothing else reaches the CDN). */
        public BinaryResponse download(Task task, int index, RequestOptions o) {
            if (!"succeeded".equals(task.status())) {
                throw new VberException("task " + task.id() + " is " + task.status() + "; only succeeded tasks have results");
            }
            List<String> urls = task.outputUrls();
            if (index < 0 || index >= urls.size()) {
                throw new VberException("task " + task.id() + " has no result file at index " + index);
            }
            return download(urls.get(index), o);
        }

        /** Streams the main result file to path; returns the bytes written. */
        public long downloadTo(Task task, Path path) { return downloadTo(task, path, RequestOptions.NONE); }

        public long downloadTo(Task task, Path path, RequestOptions o) {
            return download(task, 0, o).saveTo(path);
        }

        /**
         * Streams every result file of a succeeded task into {@code directory/<task id>/}, under the
         * names of {@link Task#outputFiles()}. A file already there is kept, so a second call fetches
         * only what is missing; a link that has expired is renewed. Throws {@link DownloadException}
         * when a file could not be saved: the others are kept.
         */
        public List<SavedFile> downloadAll(Task task, Path directory) { return downloadAll(task, directory, RequestOptions.NONE); }

        public List<SavedFile> downloadAll(Task task, Path directory, RequestOptions o) {
            if (!"succeeded".equals(task.status())) {
                throw new VberException("task " + task.id() + " is " + task.status() + "; only succeeded tasks have results");
            }
            List<OutputFile> files = new ArrayList<>(task.outputFiles());
            if (files.isEmpty()) {
                throw new VberException("task " + task.id() + " has no result files" + (task.outputExpired() ? ": they have expired" : ""));
            }
            if (task.id() == null || !task.id().matches("[A-Za-z0-9_-]+")) {
                throw new VberException("not a task id: " + task.id());
            }
            Path folder = directory.resolve(task.id());
            try {
                java.nio.file.Files.createDirectories(folder);
            } catch (IOException e) {
                throw new VberException("cannot create " + folder, e);
            }
            List<SavedFile> saved = new ArrayList<>();
            Map<OutputFile, VberException> failed = new LinkedHashMap<>();
            boolean renewable = true;
            for (int i = 0; i < files.size(); i++) {
                try {
                    try {
                        saved.add(save(files.get(i), folder, o));
                    } catch (ApiException e) {
                        if (!renewable || e.status() == null || !List.of(403, 404, 410).contains(e.status())) {
                            throw e;
                        }
                        // A signed link lives shorter than its file: reading the task again gives a new one.
                        String old = files.get(i).url();
                        List<OutputFile> fresh = renewed(task.id(), o);
                        files.replaceAll(f -> fresh.stream().filter(n -> n.filename().equals(f.filename())).findFirst().orElse(f));
                        renewable = !files.get(i).url().equals(old);
                        if (!renewable) {
                            throw e;
                        }
                        saved.add(save(files.get(i), folder, o));
                    }
                } catch (VberException e) {
                    failed.put(files.get(i), e);
                }
            }
            if (!failed.isEmpty()) {
                throw new DownloadException(task.id(), saved, failed);
            }
            return saved;
        }

        private List<OutputFile> renewed(String id, RequestOptions o) {
            try {
                return retrieve(id, o).outputFiles();
            } catch (VberException e) {
                return List.of();
            }
        }

        private SavedFile save(OutputFile file, Path folder, RequestOptions o) {
            Path path = folder.resolve(file.filename());
            if (java.nio.file.Files.isRegularFile(path)) {
                return new SavedFile(file, path, path.toFile().length(), true);
            }
            BinaryResponse r = download(file.url(), o);
            if (file.format() == null) {
                path = folder.resolve(file.filename() + FileInput.extension(r.contentType()));
                if (java.nio.file.Files.isRegularFile(path)) {
                    r.close();
                    return new SavedFile(file, path, path.toFile().length(), true);
                }
            }
            return new SavedFile(file, path, r.saveTo(path), false);
        }
    }

    /** OpenAI Videos-compatible endpoints; every video is a task (task_…). */
    public static final class Videos extends Base {
        public Videos(HttpCore http) { super(http); }

        public Video create(VideoCreateParams p) { return create(p, RequestOptions.NONE); }

        /** inputReference may be a FileInput (sent as multipart). */
        public Video create(VideoCreateParams p, RequestOptions o) {
            Map<String, Object> b = body(p);
            Object ref = b.get("input_reference");
            if (ref instanceof FileInput) {
                b.remove("input_reference");
                Map<String, List<FileInput>> parts = new LinkedHashMap<>();
                parts.put("input_reference", List.of((FileInput) ref));
                Multipart.Body mp = Multipart.encode(b, parts);
                return http.json(Call.raw("POST", "/v1/videos", mp.bytes, mp.contentType), o, Video.class);
            }
            return http.json(Call.post("/v1/videos", b), o, Video.class);
        }

        public Quote quote(VideoCreateParams p) { return quote("/v1/videos", p, RequestOptions.NONE); }

        public Quote quote(VideoCreateParams p, RequestOptions o) { return quote("/v1/videos", p, o); }

        public Video retrieve(String id) { return retrieve(id, RequestOptions.NONE); }

        public Video retrieve(String id, RequestOptions o) {
            return http.json(Call.get("/v1/videos/" + HttpCore.pathId(id)), o, Video.class);
        }

        public Page<Video> list(VideoListParams p) { return list(p, RequestOptions.NONE); }

        /** Newest first; iterating the page walks every following page (with the same options). */
        public Page<Video> list(VideoListParams p, RequestOptions o) {
            Call c = Call.get("/v1/videos");
            p.toMap().forEach(c::query);
            VideoList res = http.json(c, o, VideoList.class);
            return new Page<>(res.data(), res.hasMore() ? res.lastId() : null, after -> {
                VideoListParams next = new VideoListParams();
                p.toMap().forEach(next::put);
                return list(next.after(after), o);
            }, res.meta());
        }

        /**
         * Deletes a finished video's files, or cancels one still queued (not charged). A video that has
         * started (in_progress) throws TaskNotCancellableException until it completes.
         */
        public VideoDeleted delete(String id) { return delete(id, RequestOptions.NONE); }

        public VideoDeleted delete(String id, RequestOptions o) {
            return http.json(Call.get("/v1/videos/" + HttpCore.pathId(id)).method("DELETE"), o, VideoDeleted.class);
        }

        /** The MP4 (variant null) or "thumbnail"; the SDK follows the redirect without the API key. */
        public BinaryResponse downloadContent(String id, String variant) { return downloadContent(id, variant, RequestOptions.NONE); }

        /** Same; the options apply to the API call, and only their timeout and maxRetries to the file host. */
        public BinaryResponse downloadContent(String id, String variant, RequestOptions o) {
            Call c = Call.get("/v1/videos/" + HttpCore.pathId(id) + "/content");
            if (variant != null && !"video".equals(variant)) {
                c.query("variant", variant);
            }
            return redirected(c, o, m -> new NotFoundException("expected a redirect to the video file", m.status(), null, null, null,
                    m.requestId(), null, null, m.headers(), null));
        }
    }

    /** Input files for URL parameters, and the account's asset library. */
    public static final class Files extends Base {
        public Files(HttpCore http) { super(http); }

        /** Registers a file and returns its pre-signed upload instructions. */
        public FileObject create(String filename, String contentType, long size, String sha256) {
            return create(filename, contentType, size, sha256, RequestOptions.NONE);
        }

        public FileObject create(String filename, String contentType, long size, String sha256, RequestOptions o) {
            return create(FileCreateParams.of(filename, contentType, size).sha256(sha256), o);
        }

        /**
         * Registers a file and returns its pre-signed upload instructions ({@code upload()}). With
         * purpose "library" (which needs sha256) a file the library already holds comes back as it is,
         * without {@code upload()}: there is nothing to send.
         */
        public FileObject create(FileCreateParams p) { return create(p, RequestOptions.NONE); }

        public FileObject create(FileCreateParams p, RequestOptions o) {
            return http.json(Call.post("/v1/files", p.toMap()), o, FileObject.class);
        }

        public FileObject retrieve(String id) { return retrieve(id, RequestOptions.NONE); }

        public FileObject retrieve(String id, RequestOptions o) {
            return http.json(Call.get("/v1/files/" + HttpCore.pathId(id)), o, FileObject.class);
        }

        public Page<FileObject> list() { return list(new FileListParams(), RequestOptions.NONE); }

        public Page<FileObject> list(FileListParams p) { return list(p, RequestOptions.NONE); }

        /** Lists the asset library, newest first; iterating the page walks every following page (with the same options). */
        public Page<FileObject> list(FileListParams p, RequestOptions o) {
            Call c = Call.get("/v1/files");
            p.toMap().forEach(c::query);
            FileList res = http.json(c, o, FileList.class);
            return new Page<>(res.data(), res.nextCursor(), cursor -> {
                FileListParams next = new FileListParams();
                p.toMap().forEach(next::put);
                return list(next.cursor(cursor), o);
            }, res.meta());
        }

        /** Renames, moves (folder; "" is the top level) or re-tags a library file; only the members set are sent. */
        public FileObject update(String id, FileUpdateParams p) { return update(id, p, RequestOptions.NONE); }

        public FileObject update(String id, FileUpdateParams p, RequestOptions o) {
            return http.json(Call.post("/v1/files/" + HttpCore.pathId(id), p.toMap()).method("PATCH"), o, FileObject.class);
        }

        /** Deletes a file and its content at once. */
        public FileDeleted delete(String id) { return delete(id, RequestOptions.NONE); }

        public FileDeleted delete(String id, RequestOptions o) {
            return http.json(Call.get("/v1/files/" + HttpCore.pathId(id)).method("DELETE"), o, FileDeleted.class);
        }

        /**
         * What the asset library holds against what it may hold, with its folders, and whether the
         * account has opened it (enabled()). While it is not open, minPaid() is the total the account
         * must have paid before it can open it, paid() what it has paid so far and eligible() whether
         * enable() would succeed now.
         */
        public FileUsage usage() { return usage(RequestOptions.NONE); }

        public FileUsage usage(RequestOptions o) { return http.json(Call.get("/v1/files/usage"), o, FileUsage.class); }

        /**
         * Opens the account's asset library; nothing can be added to it before. Done once per account
         * and free; opening an open library changes nothing. An account that has not paid minPaid() in
         * total yet is refused with a BadRequestException (invalid_parameter) whose message names both
         * amounts. upload never opens the library for you.
         */
        public FileUsage enable() { return enable(RequestOptions.NONE); }

        public FileUsage enable(RequestOptions o) {
            return http.json(Call.get("/v1/files/enable").method("POST"), o, FileUsage.class);
        }

        /** The content of a library file; the SDK follows the redirect to storage without the API key. */
        public BinaryResponse downloadContent(String id) { return downloadContent(id, RequestOptions.NONE); }

        /** Same; the options apply to the API call, and only their timeout and maxRetries to the file host. */
        public BinaryResponse downloadContent(String id, RequestOptions o) {
            return redirected(Call.get("/v1/files/" + HttpCore.pathId(id) + "/content"), o,
                    m -> new VberException("expected a redirect to the file, got HTTP " + m.status()));
        }

        /**
         * Registers the bytes (with their SHA-256), PUTs them to the pre-signed URL without the API key
         * and waits until the file is ready (60 s). Pass {@code file.url()} (or {@code file.id()}) to
         * any URL parameter.
         */
        public FileObject upload(FileInput file) { return upload(file, null, RequestOptions.NONE); }

        /**
         * Same; the options apply to the API calls (the idempotency key to the registration), and only
         * their timeout and maxRetries to the upload to storage.
         */
        public FileObject upload(FileInput file, RequestOptions o) { return upload(file, null, o); }

        /**
         * Uploads with the library options: with purpose "library" ({@code FileUploadParams.library()})
         * the file is kept until it is deleted, and bytes the library already holds are not sent again:
         * that file is returned.
         */
        public FileObject upload(FileInput file, FileUploadParams p) { return upload(file, p, RequestOptions.NONE); }

        public FileObject upload(FileInput file, FileUploadParams p, RequestOptions o) {
            String type = file.contentType();
            if (type == null) {
                throw new VberException("upload needs a content type (FileInput contentType)");
            }
            byte[] bytes = file.bytes();
            FileCreateParams reg = FileCreateParams.of(file.filename(), type, bytes.length).sha256(sha256(bytes));
            Map<String, Object> options = p == null ? Map.of() : p.toMap();
            options.forEach(reg::put);
            FileObject f = create(reg, o);
            if (f.upload() != null) {
                Call put = Call.raw(f.upload().method(), f.upload().url(), bytes, null).external();
                f.upload().headers().forEach(put::header);
                http.send(put, external(o));
            } else if (!"library".equals(options.get("purpose"))) {
                throw new VberException("the file has no upload instructions");
            } else if ("ready".equals(f.status())) {
                // The library already holds these bytes: there is nothing to send or to wait for.
                return f;
            }
            Instant deadline = Instant.now().plusSeconds(60);
            long interval = 250;
            while (true) {
                FileObject cur = retrieve(f.id(), o);
                if ("ready".equals(cur.status())) {
                    return cur;
                }
                if ("rejected".equals(cur.status())) {
                    throw new FileRejectedException("file " + cur.id() + " was rejected by validation");
                }
                if (Instant.now().isAfter(deadline)) {
                    throw new VberException("file " + cur.id() + " is still " + cur.status() + " after the wait");
                }
                http.sleep(Duration.ofMillis(interval));
                interval = Math.min(2000, interval * 2);
            }
        }

        private static String sha256(byte[] b) {
            try {
                StringBuilder s = new StringBuilder();
                for (byte x : MessageDigest.getInstance("SHA-256").digest(b)) {
                    s.append(String.format("%02x", x));
                }
                return s.toString();
            } catch (NoSuchAlgorithmException e) {
                throw new IllegalStateException(e);
            }
        }
    }

    /** /v1/account. */
    public static final class AccountResource extends Base {
        public AccountResource(HttpCore http) { super(http); }

        /** Balance, available amount, every concurrency pool with what is in use and queued, and the calling key's limits. */
        public Account retrieve() { return retrieve(RequestOptions.NONE); }

        public Account retrieve(RequestOptions o) { return http.json(Call.get("/v1/account"), o, Account.class); }
    }

    /** Anthropic Messages-compatible endpoint. */
    public static final class Messages extends Base {
        public Messages(HttpCore http) { super(http); }

        public Message create(MessageParams p) { return create(p, RequestOptions.NONE); }

        public Message create(MessageParams p, RequestOptions o) {
            return http.json(Call.post("/v1/messages", body(p)), o, Message.class);
        }

        /** Streams the events; close it (try-with-resources). */
        public Stream<StreamEvent> stream(MessageParams p) { return stream(p, RequestOptions.NONE); }

        public Stream<StreamEvent> stream(MessageParams p, RequestOptions o) { return events("/v1/messages", p, o, StreamEvent.class); }

        public Quote quote(MessageParams p) { return quote("/v1/messages", p, RequestOptions.NONE); }

        public Quote quote(MessageParams p, RequestOptions o) { return quote("/v1/messages", p, o); }
    }

    /** OpenAI Responses-compatible endpoint (stateless). */
    public static final class Responses extends Base {
        public Responses(HttpCore http) { super(http); }

        public Response create(ResponseParams p) { return create(p, RequestOptions.NONE); }

        public Response create(ResponseParams p, RequestOptions o) {
            return http.json(Call.post("/v1/responses", body(p)), o, Response.class);
        }

        /** Streams the events; close it (try-with-resources). */
        public Stream<StreamEvent> stream(ResponseParams p) { return stream(p, RequestOptions.NONE); }

        public Stream<StreamEvent> stream(ResponseParams p, RequestOptions o) { return events("/v1/responses", p, o, StreamEvent.class); }

        public Quote quote(ResponseParams p) { return quote("/v1/responses", p, RequestOptions.NONE); }

        public Quote quote(ResponseParams p, RequestOptions o) { return quote("/v1/responses", p, o); }
    }
}
