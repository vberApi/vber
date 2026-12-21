package ai.vber.sdk;

import ai.vber.sdk.errors.VberException;
import java.io.IOException;
import java.io.InputStream;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;

/** A binary body (speech audio, a downloaded result file), streamed. Close it, or read it fully. */
public final class BinaryResponse implements AutoCloseable {
    private final InputStream body;
    private final String contentType;
    private final ResponseMeta meta;

    public BinaryResponse(InputStream body, String contentType, ResponseMeta meta) {
        this.body = body;
        this.contentType = contentType;
        this.meta = meta;
    }

    public InputStream body() { return body; }
    public String contentType() { return contentType; }
    /** Transport facts; meta().cost() is the charge of a speech synthesis. */
    public ResponseMeta meta() { return meta; }

    /** Reads the whole body and closes it. */
    public byte[] bytes() {
        try (InputStream in = body) {
            return in.readAllBytes();
        } catch (IOException e) {
            throw new VberException("reading the body failed: " + e.getMessage(), e);
        }
    }

    /** Streams the body to a file (replacing it) and closes it; returns the bytes written. */
    public long saveTo(Path path) {
        try (InputStream in = body) {
            return Files.copy(in, path, StandardCopyOption.REPLACE_EXISTING);
        } catch (IOException e) {
            throw new VberException("writing " + path + " failed: " + e.getMessage(), e);
        }
    }

    @Override
    public void close() {
        try {
            body.close();
        } catch (IOException e) {
            throw new VberException("closing the body failed", e);
        }
    }
}
