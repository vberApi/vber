package ai.vber.sdk;

import ai.vber.sdk.errors.WebhookVerificationException;
import ai.vber.sdk.internal.Json;
import ai.vber.sdk.models.Task;
import ai.vber.sdk.models.WebhookEvent;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/** Webhook signature verification (X-Vber-Signature). */
public final class Webhooks {
    public static final String SIGNATURE_HEADER = "X-Vber-Signature";
    private static final Duration DEFAULT_TOLERANCE = Duration.ofMinutes(5);

    private final List<String> secrets;

    public Webhooks(List<String> secrets) {
        this.secrets = secrets == null ? List.of() : List.copyOf(secrets);
    }

    /** Verifies with the client's secret(s); see {@link #verify(byte[], String, List, Duration, Instant)}. */
    public WebhookEvent verify(byte[] payload, String signature) {
        return verify(payload, signature, secrets, DEFAULT_TOLERANCE, Instant.now());
    }

    /** Verifies a request's headers (any case) with the client's secret(s). */
    public WebhookEvent verify(byte[] payload, Map<String, ?> headers) {
        return verify(payload, headers, DEFAULT_TOLERANCE, Instant.now());
    }

    /**
     * Same, for a raw body read as a String (encoded as UTF-8 to check the signature). Pass the body
     * exactly as received, never re-serialized JSON.
     */
    public WebhookEvent verify(String rawBody, Map<String, ?> headers) {
        return verify(rawBody == null ? null : rawBody.getBytes(StandardCharsets.UTF_8), headers);
    }

    /** Same, with an explicit tolerance and clock (tests). */
    public WebhookEvent verify(byte[] payload, Map<String, ?> headers, Duration tolerance, Instant now) {
        return verify(payload, header(headers), secrets, tolerance, now);
    }

    /**
     * Checks {@code t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>} (one v1 per active secret
     * during a rotation) over the RAW body and decodes the event. A zero or negative tolerance
     * disables the timestamp check. De-duplicate deliveries on X-Event-Id (= the event id).
     */
    public static WebhookEvent verify(byte[] payload, String signature, List<String> secrets, Duration tolerance, Instant now) {
        List<String> keys = new ArrayList<>();
        if (secrets != null) {
            for (String s : secrets) {
                if (s != null && !s.isEmpty()) {
                    keys.add(s);
                }
            }
        }
        if (keys.isEmpty()) {
            throw new WebhookVerificationException("no webhook secret: configure webhookSecret or VBER_WEBHOOK_SECRET");
        }
        if (signature == null || signature.isEmpty()) {
            throw new WebhookVerificationException("missing " + SIGNATURE_HEADER + " header");
        }
        String ts = null;
        List<String> candidates = new ArrayList<>();
        for (String part : signature.split(",")) {
            String[] kv = part.trim().split("=", 2);
            if (kv.length == 2 && kv[0].equals("t")) {
                ts = kv[1];
            } else if (kv.length == 2 && kv[0].equals("v1") && !kv[1].isEmpty()) {
                candidates.add(kv[1].toLowerCase(Locale.ROOT));
            }
        }
        if (ts == null || !ts.matches("\\d+") || candidates.isEmpty()) {
            throw new WebhookVerificationException("malformed signature header");
        }
        if (tolerance != null && !tolerance.isZero() && !tolerance.isNegative()) {
            long age = Math.abs(now.getEpochSecond() - Long.parseLong(ts));
            if (age > tolerance.getSeconds()) {
                throw new WebhookVerificationException("signature timestamp is outside the tolerance (replayed or clock skew)");
            }
        }
        boolean ok = false;
        for (String key : keys) {
            byte[] expected = hmacHex(key, ts, payload).getBytes(StandardCharsets.US_ASCII);
            for (String c : candidates) {
                ok |= MessageDigest.isEqual(expected, c.getBytes(StandardCharsets.US_ASCII));
            }
        }
        if (!ok) {
            throw new WebhookVerificationException("signature does not match");
        }
        try {
            return Json.MAPPER.readValue(payload, WebhookEvent.class);
        } catch (IOException e) {
            throw new WebhookVerificationException("the signed body is not JSON", e);
        }
    }

    /** A signature header for {@code payload} — for tests of your own webhook handler. */
    public static String sign(byte[] payload, String secret, Instant at) {
        String ts = Long.toString(at.getEpochSecond());
        return "t=" + ts + ",v1=" + hmacHex(secret, ts, payload);
    }

    /** Same, for a raw body held as a String (encoded as UTF-8). */
    public static String sign(String rawBody, String secret, Instant at) {
        return sign(rawBody.getBytes(StandardCharsets.UTF_8), secret, at);
    }

    /** The task snapshot of a task.* event. */
    public static Task task(WebhookEvent event) {
        return Json.MAPPER.convertValue(event.data(), Task.class);
    }

    private static String hmacHex(String secret, String ts, byte[] payload) {
        try {
            Mac mac = Mac.getInstance("HmacSHA256");
            mac.init(new SecretKeySpec(secret.getBytes(StandardCharsets.UTF_8), "HmacSHA256"));
            mac.update((ts + ".").getBytes(StandardCharsets.UTF_8));
            byte[] sum = mac.doFinal(payload);
            StringBuilder b = new StringBuilder();
            for (byte x : sum) {
                b.append(String.format("%02x", x));
            }
            return b.toString();
        } catch (GeneralSecurityException e) {
            throw new IllegalStateException("HmacSHA256 unavailable", e);
        }
    }

    private static String header(Map<String, ?> headers) {
        for (Map.Entry<String, ?> e : headers.entrySet()) {
            if (e.getKey() != null && e.getKey().equalsIgnoreCase(SIGNATURE_HEADER)) {
                Object v = e.getValue();
                if (v instanceof List) {
                    List<String> parts = new ArrayList<>();
                    for (Object x : (List<?>) v) {
                        parts.add(String.valueOf(x));
                    }
                    return String.join(",", parts);
                }
                return v == null ? null : String.valueOf(v);
            }
        }
        return null;
    }
}
