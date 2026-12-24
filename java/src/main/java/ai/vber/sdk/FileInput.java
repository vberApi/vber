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
            Map.entry("flac", "audio/flac"), Map.entry("aac", "audio/aac"), Map.entry("avif", "image/avif"),
            Map.entry("svg", "image/svg+xml"), Map.entry("glb", "model/gltf-binary"), Map.entry("gltf", "model/gltf+json"),
            Map.entry("fbx", "model/fbx"), Map.entry("obj", "model/obj"), Map.entry("mtl", "model/mtl"),
            Map.entry("stl", "model/stl"), Map.entry("usdz", "model/vnd.usdz+zip"), Map.entry("3mf", "model/3mf"),
            Map.entry("ply", "model/ply"), Map.entry("splat", "model/splat"), Map.entry("blend", "application/x-blender"),
            Map.entry("zip", "application/zip"), Map.entry("json", "application/json"), Map.entry("pdf", "application/pdf"),
            Map.entry("txt", "text/plain"), Map.entry("md", "text/markdown"), Map.entry("csv", "text/csv"),
            Map.entry("docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"),
            Map.entry("pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation"),
            Map.entry("xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"));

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

    /** The extension, with its dot, of a content type; empty for one that names no format. */
    public static String extension(String contentType) {
        String type = contentType == null ? "" : contentType.split(";", 2)[0].trim().toLowerCase(Locale.ROOT);
        return TYPES.entrySet().stream().filter(e -> e.getValue().equals(type) && !"jpeg".equals(e.getKey()))
                .findFirst().map(e -> "." + e.getKey()).orElse("");
    }

    public byte[] bytes() { return bytes.clone(); }
    public String filename() { return filename; }
    /** MIME type, or {@code null} when unknown. */
    public String contentType() { return contentType != null ? contentType : guess(filename); }
}
