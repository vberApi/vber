package ai.vber.sdk.internal;

import com.fasterxml.jackson.core.type.TypeReference;
import ai.vber.sdk.errors.ApiException;
import ai.vber.sdk.errors.AuthenticationException;
import ai.vber.sdk.errors.BadRequestException;
import ai.vber.sdk.errors.BillingException;
import ai.vber.sdk.errors.ConflictException;
import ai.vber.sdk.errors.ContentRejectedException;
import ai.vber.sdk.errors.GatewayTimeoutException;
import ai.vber.sdk.errors.GenerationFailedException;
import ai.vber.sdk.errors.IdempotencyKeyReusedException;
import ai.vber.sdk.errors.InputUnprocessableException;
import ai.vber.sdk.errors.InternalServerException;
import ai.vber.sdk.errors.MaxCostEstimateExceededException;
import ai.vber.sdk.errors.ModelRetiredException;
import ai.vber.sdk.errors.NotFoundException;
import ai.vber.sdk.errors.PermissionDeniedException;
import ai.vber.sdk.errors.QueueFullException;
import ai.vber.sdk.errors.RateLimitException;
import ai.vber.sdk.errors.ServiceUnavailableException;
import ai.vber.sdk.errors.TaskNotCancellableException;
import ai.vber.sdk.errors.UnprocessableEntityException;
import java.time.Duration;
import java.time.ZonedDateTime;
import java.time.format.DateTimeFormatter;
import java.util.Collections;
import java.util.Map;

/**
 * Maps error bodies to typed exceptions: the platform envelope or the Anthropic one of
 * /v1/messages; the class follows the platform code, then the HTTP status.
 */
public final class Errors {
    @FunctionalInterface
    private interface Ctor {
        ApiException make(String message, Integer status, String type, String code, String param, String requestId,
                          Duration retryAfter, Map<String, Object> details, Map<String, String> headers, String body);
    }

    private static final Map<String, Ctor> BY_CODE = Map.ofEntries(
            Map.entry("invalid_parameter", BadRequestException::new),
            Map.entry("missing_parameter", BadRequestException::new),
            Map.entry("unsupported_parameter", BadRequestException::new),
            Map.entry("invalid_json", BadRequestException::new),
            Map.entry("invalid_api_key", AuthenticationException::new),
            Map.entry("revoked_api_key", AuthenticationException::new),
            Map.entry("insufficient_balance", BillingException::new),
            Map.entry("spend_limit_exceeded", BillingException::new),
            Map.entry("max_cost_estimate_exceeded", MaxCostEstimateExceededException::new),
            Map.entry("account_restricted", BillingException::new),
            Map.entry("account_suspended", PermissionDeniedException::new),
            Map.entry("ip_not_allowed", PermissionDeniedException::new),
            Map.entry("scope_not_allowed", PermissionDeniedException::new),
            Map.entry("model_not_found", NotFoundException::new),
            Map.entry("model_retired", ModelRetiredException::new),
            Map.entry("resource_not_found", NotFoundException::new),
            Map.entry("request_in_progress", ConflictException::new),
            Map.entry("task_not_cancellable", TaskNotCancellableException::new),
            Map.entry("idempotency_key_reused", IdempotencyKeyReusedException::new),
            Map.entry("content_rejected", ContentRejectedException::new),
            Map.entry("input_unprocessable", InputUnprocessableException::new),
            Map.entry("concurrency_limit_exceeded", RateLimitException::new),
            Map.entry("rate_limit_exceeded", RateLimitException::new),
            Map.entry("rejection_rate_exceeded", RateLimitException::new),
            Map.entry("queue_full", QueueFullException::new),
            // Only ever the error code of a task that waited too long in the queue, never an HTTP error.
            Map.entry("queue_timeout", RateLimitException::new),
            Map.entry("internal_error", InternalServerException::new),
            Map.entry("generation_failed", GenerationFailedException::new),
            Map.entry("service_unavailable", ServiceUnavailableException::new),
            Map.entry("timeout", GatewayTimeoutException::new));

    private static final Map<Integer, Ctor> BY_STATUS = Map.ofEntries(
            Map.entry(400, BadRequestException::new),
            Map.entry(401, AuthenticationException::new),
            Map.entry(402, BillingException::new),
            Map.entry(403, PermissionDeniedException::new),
            Map.entry(404, NotFoundException::new),
            Map.entry(409, ConflictException::new),
            Map.entry(422, UnprocessableEntityException::new),
            Map.entry(429, RateLimitException::new),
            Map.entry(500, InternalServerException::new),
            Map.entry(502, GenerationFailedException::new),
            Map.entry(503, ServiceUnavailableException::new),
            Map.entry(504, GatewayTimeoutException::new));

    private Errors() {
    }

    /** The typed exception of an error body; {@code status} is {@code null} for a stream error event. */
    @SuppressWarnings("unchecked")
    public static ApiException make(Integer status, String body, Map<String, String> headers) {
        Map<String, Object> root = Collections.emptyMap();
        try {
            if (body != null && !body.isEmpty()) {
                root = Json.MAPPER.readValue(body, new TypeReference<Map<String, Object>>() { });
            }
        } catch (Exception ignored) {
            // not JSON: the text becomes the message
        }
        Map<String, Object> err = root.get("error") instanceof Map ? (Map<String, Object>) root.get("error") : Collections.emptyMap();
        String code = str(err.get("code"));
        Ctor ctor = code != null ? BY_CODE.get(code) : null;
        if (ctor == null && status != null) {
            ctor = BY_STATUS.get(status);
        }
        if (ctor == null) {
            ctor = ApiException::new;
        }
        String message = str(err.get("message"));
        if (message == null) {
            message = body != null && !body.isEmpty() && root.isEmpty()
                    ? body.substring(0, Math.min(500, body.length()))
                    : status != null ? "HTTP " + status : "the stream ended with an error event";
        }
        Map<String, String> h = headers == null ? Collections.emptyMap() : headers;
        String requestId = str(err.get("request_id"));
        if (requestId == null) {
            requestId = str(root.get("request_id"));
        }
        if (requestId == null) {
            requestId = h.get("x-request-id");
        }
        return ctor.make(message, status, str(err.get("type")), code, str(err.get("param")), requestId,
                retryAfter(h.get("retry-after")),
                err.get("details") instanceof Map ? (Map<String, Object>) err.get("details") : null, h, body);
    }

    /**
     * A failed transfer to or from a host other than the API (a result CDN, a pre-signed storage URL):
     * the class of its status, and a message naming only the status and the host. The response body
     * is left out: a storage error names buckets and object keys.
     */
    public static ApiException transfer(boolean upload, int status, String host, Map<String, String> headers) {
        Ctor ctor = BY_STATUS.get(status);
        if (ctor == null) {
            ctor = ApiException::new;
        }
        Map<String, String> h = headers == null ? Collections.emptyMap() : headers;
        String message = upload ? "could not upload the file: HTTP " + status + " to " + host
                : "could not download the file: HTTP " + status + " from " + host;
        return ctor.make(message, status, null, null, null, null,
                retryAfter(h.get("retry-after")), null, h, null);
    }

    private static String str(Object o) {
        return o instanceof String ? (String) o : null;
    }

    /** Retry-After as delta-seconds or an HTTP date. */
    public static Duration retryAfter(String v) {
        if (v == null || v.isEmpty()) {
            return null;
        }
        try {
            double s = Double.parseDouble(v.trim());
            return Duration.ofMillis(Math.max(0, Math.round(s * 1000)));
        } catch (NumberFormatException e) {
            try {
                ZonedDateTime at = ZonedDateTime.parse(v.trim(), DateTimeFormatter.RFC_1123_DATE_TIME);
                Duration d = Duration.between(ZonedDateTime.now(at.getZone()), at);
                return d.isNegative() ? Duration.ZERO : d;
            } catch (RuntimeException e2) {
                return null;
            }
        }
    }
}
