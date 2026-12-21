package ai.vber.sdk.internal;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.PushbackInputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

/** Server-sent-event reader (WHATWG rules: CRLF/LF/CR, multi-line data, comments). */
public final class Sse {
    /** One event. */
    public static final class Event {
        public final String event;
        public final String data;

        Event(String event, String data) {
            this.event = event;
            this.data = data;
        }
    }

    private final PushbackInputStream in;

    public Sse(InputStream in) {
        this.in = new PushbackInputStream(in, 1);
    }

    /** The next event, or {@code null} at the end of the stream. */
    public Event next() throws IOException {
        String event = null;
        List<String> data = new ArrayList<>();
        boolean seen = false;
        while (true) {
            String line = readLine();
            if (line == null) {
                return seen ? new Event(event, String.join("\n", data)) : null;
            }
            if (line.isEmpty()) {
                if (seen) {
                    return new Event(event, String.join("\n", data));
                }
                continue;
            }
            if (line.startsWith(":")) {
                continue;
            }
            int colon = line.indexOf(':');
            String field = colon < 0 ? line : line.substring(0, colon);
            String value = colon < 0 ? "" : line.substring(colon + 1);
            if (value.startsWith(" ")) {
                value = value.substring(1);
            }
            if (field.equals("data")) {
                data.add(value);
                seen = true;
            } else if (field.equals("event")) {
                event = value;
                seen = true;
            }
        }
    }

    private String readLine() throws IOException {
        ByteArrayOutputStream buf = new ByteArrayOutputStream();
        int c;
        boolean any = false;
        while ((c = in.read()) != -1) {
            any = true;
            if (c == '\n') {
                break;
            }
            if (c == '\r') {
                int next = in.read();
                if (next != '\n' && next != -1) {
                    in.unread(next);
                }
                break;
            }
            buf.write(c);
        }
        if (!any) {
            return null;
        }
        return buf.toString(StandardCharsets.UTF_8);
    }
}
