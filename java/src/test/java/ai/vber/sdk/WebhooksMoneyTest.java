package ai.vber.sdk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

import ai.vber.sdk.errors.WebhookVerificationException;
import ai.vber.sdk.internal.Sse;
import ai.vber.sdk.models.WebhookEvent;
import java.io.ByteArrayInputStream;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.time.Instant;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import org.junit.jupiter.api.Test;

class WebhooksMoneyTest {
    private static final Map<String, Object> V = Support.fixture("webhook");
    private static final byte[] BODY = ((String) V.get("body")).getBytes(StandardCharsets.UTF_8);
    private static final Instant AT = Instant.ofEpochSecond(((Number) V.get("timestamp")).longValue());
    private static final Duration TOL = Duration.ofMinutes(5);

    private static String s(String k) {
        return (String) V.get(k);
    }

    @Test
    void vector() {
        WebhookEvent ev = Webhooks.verify(BODY, s("signature"), List.of(s("secret")), TOL, AT);
        assertEquals(s("event_id"), ev.id());
        assertEquals("task.succeeded", ev.type());
        assertEquals("succeeded", Webhooks.task(ev).status());
        Webhooks.verify(BODY, s("signature_rotating"), List.of(s("secret")), TOL, AT);
        Webhooks.verify(BODY, s("signature_rotating"), List.of(s("retired_secret")), TOL, AT);
        Webhooks.verify(BODY, s("signature"), List.of("whsec_other", s("secret")), TOL, AT);
        Webhooks.verify(BODY, s("signature"), List.of(s("secret")), Duration.ZERO, AT.plusSeconds(10_000));
        assertEquals(s("signature"), Webhooks.sign(BODY, s("secret"), AT));
        assertEquals(s("event_id"), Webhooks.verify(BODY, s("signature"), List.of(s("secret")), TOL, AT).id());
        assertEquals(s("event_id"), new Webhooks(List.of(s("secret"))).verify(BODY, Map.of("x-vber-signature", List.of(s("signature"))), TOL, AT).id());
    }

    @Test
    void stringBody() {
        Webhooks hooks = new Webhooks(List.of(s("secret")));
        String header = Webhooks.sign(BODY, s("secret"), Instant.now());
        assertEquals(s("event_id"), hooks.verify(s("body"), Map.of("X-Vber-Signature", header)).id());
        String accented = "{\"id\":\"evt_1\",\"type\":\"task.succeeded\",\"note\":\"r\u00e9sum\u00e9\"}";
        String signed = Webhooks.sign(accented.getBytes(StandardCharsets.UTF_8), s("secret"), Instant.now());
        assertEquals(signed.split(",v1=")[1], Webhooks.sign(accented, s("secret"), Instant.ofEpochSecond(Long.parseLong(signed.substring(2, signed.indexOf(','))))).split(",v1=")[1]);
        assertEquals("evt_1", hooks.verify(accented, Map.of("x-vber-signature", List.of(signed))).id());
        assertThrows(WebhookVerificationException.class, () -> hooks.verify(s("body") + " ", Map.of("X-Vber-Signature", header)));
    }

    @Test
    void rejections() {
        byte[] changed = (s("body") + " ").getBytes(StandardCharsets.UTF_8);
        assertThrows(WebhookVerificationException.class, () -> Webhooks.verify(BODY, s("signature_tampered"), List.of(s("secret")), TOL, AT));
        assertThrows(WebhookVerificationException.class, () -> Webhooks.verify(changed, s("signature"), List.of(s("secret")), TOL, AT));
        assertThrows(WebhookVerificationException.class, () -> Webhooks.verify(BODY, s("signature"), List.of("whsec_wrong"), TOL, AT));
        assertThrows(WebhookVerificationException.class, () -> Webhooks.verify(BODY, s("signature"), List.of(s("secret")), TOL, AT.plusSeconds(301)));
        assertThrows(WebhookVerificationException.class, () -> Webhooks.verify(BODY, "", List.of(s("secret")), TOL, AT));
        assertThrows(WebhookVerificationException.class, () -> Webhooks.verify(BODY, "v1=abc", List.of(s("secret")), TOL, AT));
        assertThrows(WebhookVerificationException.class, () -> Webhooks.verify(BODY, s("signature"), List.of(), TOL, AT));
    }

    @Test
    void money() {
        assertEquals(1_395_500_000L, Money.toNanoUsd("1.3955"));
        assertEquals(128_965_200L, Money.toNanoUsd("0.1289652"));
        assertEquals(-4_231_000_000L, Money.toNanoUsd("-4.2310"));
        assertEquals("1.3955", Money.formatUsd(1_395_400_001L));
        assertEquals("0.0000", Money.formatUsd(0));
        assertEquals("-4.2310", Money.formatUsd(-4_231_000_000L));
        assertEquals("1.6307", Money.formatUsd(Money.toNanoUsd("0.2351") + Money.toNanoUsd("0.0001") + Money.toNanoUsd("1.3955")));
        assertThrows(IllegalArgumentException.class, () -> Money.toNanoUsd("1e3"));
        assertThrows(IllegalArgumentException.class, () -> Money.toNanoUsd("0.1234567891"));
    }

    @Test
    void sseReader() throws Exception {
        String raw = ": keep-alive\r\nevent: message_start\r\ndata: {\"a\":1}\r\n\r\ndata: line1\ndata: line2\n\ndata: 紅狐";
        Sse sse = new Sse(new ByteArrayInputStream(raw.getBytes(StandardCharsets.UTF_8)));
        List<String> got = new ArrayList<>();
        for (Sse.Event e = sse.next(); e != null; e = sse.next()) {
            got.add(e.event + "|" + e.data);
        }
        assertEquals(List.of("message_start|{\"a\":1}", "null|line1\nline2", "null|紅狐"), got);
    }

    @Test
    void version() throws Exception {
        String pom = java.nio.file.Files.readString(java.nio.file.Path.of("pom.xml"));
        java.util.regex.Matcher m = java.util.regex.Pattern.compile("<artifactId>vber-sdk</artifactId>\\s*<version>([^<]+)</version>").matcher(pom);
        org.junit.jupiter.api.Assertions.assertTrue(m.find());
        assertEquals(m.group(1), VberClient.VERSION);
    }

    /** Regression: an amount past the range of a long threw ArithmeticException. */
    @Test
    void anAmountOutOfRangeIsAnIllegalArgument() {
        for (String amount : new String[] {"9999999999", "99999999999999999999"}) {
            assertThrows(IllegalArgumentException.class, () -> Money.toNanoUsd(amount));
        }
    }
}
