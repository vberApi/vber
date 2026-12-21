package ai.vber.sdk.internal;

import ai.vber.sdk.FileInput;
import java.io.ByteArrayOutputStream;
import java.nio.charset.StandardCharsets;
import java.security.SecureRandom;
import java.util.List;
import java.util.Map;

/** multipart/form-data encoder. */
public final class Multipart {
    private static final SecureRandom RANDOM = new SecureRandom();

    private Multipart() {
    }

    /** Encoded body and its content type. */
    public static final class Body {
        public final byte[] bytes;
        public final String contentType;

        Body(byte[] bytes, String contentType) {
            this.bytes = bytes;
            this.contentType = contentType;
        }
    }

    /** Text fields (objects and lists as JSON) and file parts. */
    public static Body encode(Map<String, Object> fields, Map<String, List<FileInput>> files) {
        byte[] r = new byte[12];
        RANDOM.nextBytes(r);
        String boundary = "vber-" + hex(r);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        for (Map.Entry<String, Object> f : fields.entrySet()) {
            Object v = f.getValue();
            if (v == null) {
                continue;
            }
            String text = v instanceof String || v instanceof Number || v instanceof Boolean ? String.valueOf(v) : Json.write(v);
            write(out, "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + quote(f.getKey()) + "\"\r\n\r\n" + text + "\r\n");
        }
        for (Map.Entry<String, List<FileInput>> e : files.entrySet()) {
            for (FileInput file : e.getValue()) {
                String type = file.contentType() == null ? "application/octet-stream" : file.contentType();
                write(out, "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + quote(e.getKey()) + "\"; filename=\""
                        + quote(file.filename()) + "\"\r\nContent-Type: " + type + "\r\n\r\n");
                out.writeBytes(file.bytes());
                write(out, "\r\n");
            }
        }
        write(out, "--" + boundary + "--\r\n");
        return new Body(out.toByteArray(), "multipart/form-data; boundary=" + boundary);
    }

    private static void write(ByteArrayOutputStream out, String s) {
        out.writeBytes(s.getBytes(StandardCharsets.UTF_8));
    }

    private static String quote(String s) {
        return s.replace("\"", "").replace("\r", "").replace("\n", "");
    }

    private static String hex(byte[] b) {
        StringBuilder sb = new StringBuilder();
        for (byte x : b) {
            sb.append(String.format("%02x", x));
        }
        return sb.toString();
    }
}
