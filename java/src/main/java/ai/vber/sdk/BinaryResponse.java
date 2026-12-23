package ai.vber.sdk;

import ai.vber.sdk.errors.ConnectionException;
import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.internal.HttpCore;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.file.AccessDeniedException;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardCopyOption;
import java.nio.file.StandardOpenOption;
import java.util.UUID;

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
            throw lost(e);
        }
    }

    /**
     * Streams the body to a file and closes it; returns the bytes written. The file appears (or
     * replaces the one there, keeping its permissions; through a link, the file it points to) only
     * when it is complete: until then the bytes are in a temporary file beside it. A device or a pipe
     * (/dev/stdout) is written directly, and so is a writable file in a directory where no file can be
     * created (a transfer cut off then leaves it partial).
     */
    public long saveTo(Path path) {
        try (InputStream in = body) {
            Path target = Files.exists(path) ? path.toRealPath() : path;
            boolean exists = Files.exists(target);
            if (exists && !Files.isRegularFile(target)) {
                try (OutputStream out = Files.newOutputStream(target, StandardOpenOption.WRITE)) {
                    return copy(in, out);
                }
            }
            Path part = target.resolveSibling(target.getFileName() + "." + UUID.randomUUID() + ".part");
            OutputStream out;
            try {
                out = Files.newOutputStream(part, StandardOpenOption.CREATE_NEW, StandardOpenOption.WRITE);
            } catch (AccessDeniedException denied) {
                if (!exists) {
                    throw denied;
                }
                OutputStream direct;
                try {
                    direct = Files.newOutputStream(target, StandardOpenOption.WRITE, StandardOpenOption.TRUNCATE_EXISTING);
                } catch (IOException e) {
                    throw denied;
                }
                try (OutputStream o = direct) {
                    return copy(in, o);
                }
            }
            try {
                long n;
                try (OutputStream o = out) {
                    n = copy(in, o);
                }
                if (exists) {
                    keepPermissions(target, part);
                }
                Files.move(part, target, StandardCopyOption.REPLACE_EXISTING);
                return n;
            } finally {
                Files.deleteIfExists(part);
            }
        } catch (IOException e) {
            throw new VberException("writing " + path + " failed: " + e.getMessage(), e);
        }
    }

    private long copy(InputStream in, OutputStream out) throws IOException {
        long n = 0;
        byte[] buf = new byte[65536];
        for (int r = read(in, buf); r >= 0; r = read(in, buf)) {
            out.write(buf, 0, r);
            n += r;
        }
        return n;
    }

    /** Gives the new file the POSIX permissions of the one it replaces (where the file system has them). */
    private static void keepPermissions(Path from, Path to) throws IOException {
        try {
            Files.setPosixFilePermissions(to, Files.getPosixFilePermissions(from));
        } catch (UnsupportedOperationException e) {
            // Not a POSIX file system: the new file keeps the default permissions.
        }
    }

    private int read(InputStream in, byte[] buf) {
        try {
            return in.read(buf);
        } catch (IOException e) {
            throw lost(e);
        }
    }

    private ConnectionException lost(IOException e) {
        ConnectionException err = new ConnectionException("the connection was lost while reading the body: " + HttpCore.reason(e), e);
        err.attachIdempotencyKey(meta.idempotencyKey());
        return err;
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
