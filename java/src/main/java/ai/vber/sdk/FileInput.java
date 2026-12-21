package ai.vber.sdk;

import ai.vber.sdk.errors.VberException;
import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Locale;
import java.util.Map;

/** Binary input for multipart parameters and uploads. */
public final class FileInput {
    private static final Map<String, String> TYPES = Map.ofEntries(
            Map.entry("png", "image/png"), Map.entry("jpg", "image/jpeg"), Map.entry("jpeg", "image/jpeg"),
            Map.entry("webp", "image/webp"), Map.entry("gif", "image/gif"), Map.entry("mp4", "video/mp4"),
            Map.entry("mov", "video/quicktime"), Map.entry("webm", "video/webm"), Map.entry("mp3", "audio/mpeg"),
            Map.entry("wav", "audio/wav"), Map.entry("m4a", "audio/mp4"), Map.entry("ogg", "audio/ogg"),
            Map.entry("flac", "audio/flac"));

    private final byte[] bytes;
    private final String filename;
    private final String contentType;

    public FileInput(byte[] bytes, String filename, String contentType) {
        this.bytes = bytes.clone();
        this.filename = filename == null ? "file" : filename;
        this.contentType = contentType;
    }

    /**
     * Bytes already in memory, such as an upload your own server received. {@code contentType} may be
     * {@code null}: it is then guessed from the filename's extension.
     */
    public static FileInput of(byte[] data, String filename, String contentType) {
        return new FileInput(data, filename, contentType);
    }

    /** Reads a local file; the MIME type is guessed from the extension. */
    public static FileInput of(Path path) {
        try {
            String name = path.getFileName().toString();
            return new FileInput(Files.readAllBytes(path), name, guess(name));
        } catch (IOException e) {
            throw new VberException("cannot read " + path, e);
        }
    }

    public static String guess(String name) {
        int dot = name.lastIndexOf('.');
        return dot < 0 ? null : TYPES.get(name.substring(dot + 1).toLowerCase(Locale.ROOT));
    }

    public byte[] bytes() { return bytes.clone(); }
    public String filename() { return filename; }
    /** MIME type, or {@code null} when unknown. */
    public String contentType() { return contentType != null ? contentType : guess(filename); }
}
