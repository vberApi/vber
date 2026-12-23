package ai.vber.sdk;

import ai.vber.sdk.errors.ApiException;
import ai.vber.sdk.internal.Json;
import ai.vber.sdk.models.ChatCompletion;
import ai.vber.sdk.models.ChatCompletionChunk;
import ai.vber.sdk.models.ChatUsage;
import java.io.InputStream;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;

/** A chat completion stream; {@link #usage()} (tokens and cost) is set once it has ended. */
public final class ChatCompletionStream extends Stream<ChatCompletionChunk> {
    private ChatUsage usage;
    private ChatCompletionChunk head;
    private final TreeMap<Integer, Acc> choices = new TreeMap<>();

    private static final class Acc {
        final StringBuilder content = new StringBuilder();
        final StringBuilder reasoning = new StringBuilder();
        final StringBuilder refusal = new StringBuilder();
        String finish;
        final TreeMap<Integer, Map<String, Object>> tools = new TreeMap<>();
    }

    public ChatCompletionStream(InputStream body, ResponseMeta meta) {
        super(body, ChatCompletionChunk.class, meta);
    }

    /** Final usage (tokens and cost); {@code null} until the last chunk was read. */
    public ChatUsage usage() {
        return usage;
    }

    @Override
    @SuppressWarnings("unchecked")
    protected void onItem(ChatCompletionChunk c) {
        if (head == null) {
            head = c;
        }
        if (c.usage() != null) {
            usage = c.usage();
        }
        if (c.choices() == null) {
            return;
        }
        for (ChatCompletionChunk.ChunkChoice ch : c.choices()) {
            Acc a = choices.computeIfAbsent(ch.index(), i -> new Acc());
            ChatCompletionChunk.Delta d = ch.delta();
            if (d != null) {
                if (d.content() != null) {
                    a.content.append(d.content());
                }
                if (d.reasoningContent() != null) {
                    a.reasoning.append(d.reasoningContent());
                }
                if (d.refusal() != null) {
                    a.refusal.append(d.refusal());
                }
                if (d.toolCalls() != null) {
                    for (ChatCompletionChunk.DeltaToolCall t : d.toolCalls()) {
                        Map<String, Object> prev = a.tools.computeIfAbsent(t.index(), i -> {
                            Map<String, Object> m = new LinkedHashMap<>();
                            m.put("id", "");
                            m.put("type", "function");
                            Map<String, Object> f = new LinkedHashMap<>();
                            f.put("name", "");
                            f.put("arguments", "");
                            m.put("function", f);
                            return m;
                        });
                        if (t.id() != null) {
                            prev.put("id", t.id());
                        }
                        if (t.function() != null) {
                            Map<String, Object> f = (Map<String, Object>) prev.get("function");
                            f.put("name", f.get("name") + (t.function().name() == null ? "" : t.function().name()));
                            f.put("arguments", f.get("arguments") + (t.function().arguments() == null ? "" : t.function().arguments()));
                        }
                    }
                }
            }
            if (ch.finishReason() != null) {
                a.finish = ch.finishReason();
            }
        }
    }

    /** Reads the rest of the stream and joins it into one ChatCompletion. */
    public ChatCompletion finalCompletion() {
        for (ChatCompletionChunk ignored : this) {
            // drain
        }
        if (head == null || usage == null) {
            ApiException err = new ApiException("the stream ended before its final usage chunk", null, null, null, null, null, null, null, null, null);
            err.attachUnreadable(meta().idempotencyKey());
            throw err;
        }
        List<Map<String, Object>> out = new ArrayList<>();
        for (Map.Entry<Integer, Acc> e : choices.entrySet()) {
            Acc a = e.getValue();
            Map<String, Object> msg = new LinkedHashMap<>();
            msg.put("role", "assistant");
            msg.put("content", a.content.length() > 0 || a.tools.isEmpty() ? a.content.toString() : null);
            if (a.reasoning.length() > 0) {
                msg.put("reasoning_content", a.reasoning.toString());
            }
            if (a.refusal.length() > 0) {
                msg.put("refusal", a.refusal.toString());
            }
            if (!a.tools.isEmpty()) {
                msg.put("tool_calls", new ArrayList<>(a.tools.values()));
            }
            Map<String, Object> choice = new LinkedHashMap<>();
            choice.put("index", e.getKey());
            choice.put("message", msg);
            choice.put("finish_reason", a.finish == null ? "stop" : a.finish);
            out.add(choice);
        }
        Map<String, Object> m = new LinkedHashMap<>();
        m.put("id", head.id());
        m.put("object", "chat.completion");
        m.put("created", head.created());
        m.put("model", head.model());
        m.put("choices", out);
        m.put("usage", Json.MAPPER.convertValue(usage, Map.class));
        ChatCompletion cc = Json.MAPPER.convertValue(m, ChatCompletion.class);
        cc.attachMeta(meta());
        return cc;
    }

    /** Only the text deltas of the first choice, joined, after reading the whole stream. */
    public String text() {
        StringBuilder b = new StringBuilder();
        for (ChatCompletionChunk c : this) {
            if (c.choices() != null && !c.choices().isEmpty() && c.choices().get(0).delta() != null && c.choices().get(0).delta().content() != null) {
                b.append(c.choices().get(0).delta().content());
            }
        }
        return b.toString();
    }
}
