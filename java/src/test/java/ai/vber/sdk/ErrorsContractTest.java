package ai.vber.sdk;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.PropertyNamingStrategies;
import ai.vber.sdk.Support.Reply;
import ai.vber.sdk.Support.Server;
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
import ai.vber.sdk.errors.VberException;
import ai.vber.sdk.errors.UnprocessableEntityException;
import ai.vber.sdk.internal.Errors;
import ai.vber.sdk.models.Account;
import ai.vber.sdk.models.ChatCompletion;
import ai.vber.sdk.models.ChatCompletionChunk;
import ai.vber.sdk.models.ChatUsage;
import ai.vber.sdk.models.EmbeddingsResponse;
import ai.vber.sdk.models.FileDeleted;
import ai.vber.sdk.models.FileList;
import ai.vber.sdk.models.FileMedia;
import ai.vber.sdk.models.FileObject;
import ai.vber.sdk.models.FileUsage;
import ai.vber.sdk.models.ImagesResponse;
import ai.vber.sdk.models.Model;
import ai.vber.sdk.models.ModelDetail;
import ai.vber.sdk.models.ModelList;
import ai.vber.sdk.models.ModelPricing;
import ai.vber.sdk.models.PriceItem;
import ai.vber.sdk.models.Quote;
import ai.vber.sdk.models.Task;
import ai.vber.sdk.models.TaskError;
import ai.vber.sdk.models.TaskList;
import ai.vber.sdk.models.TranscriptionResponse;
import ai.vber.sdk.models.Video;
import ai.vber.sdk.models.VideoDeleted;
import ai.vber.sdk.models.VideoList;
import ai.vber.sdk.models.WebhookEvent;
import ai.vber.sdk.params.BillableParams;
import ai.vber.sdk.params.ChatCompletionParams;
import ai.vber.sdk.params.EmbeddingParams;
import ai.vber.sdk.params.ImageGenerateParams;
import ai.vber.sdk.params.ImageEditParams;
import ai.vber.sdk.params.SpeechParams;
import ai.vber.sdk.params.TranscriptionParams;
import ai.vber.sdk.params.TaskCreateParams;
import ai.vber.sdk.params.MessageParams;
import ai.vber.sdk.params.ResponseParams;
import ai.vber.sdk.params.VideoCreateParams;
import java.lang.reflect.Field;
import java.nio.file.Files;
import java.util.HashSet;
import java.util.Iterator;
import java.util.Map;
import java.util.Set;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;
import org.junit.jupiter.api.Test;

class ErrorsContractTest {
    @ParameterizedTest
    @CsvSource({
        "error_401, AuthenticationException, 401, authentication_error, invalid_api_key",
        "error_404_model, NotFoundException, 404, not_found_error, model_not_found",
        "error_404_model_retired, ModelRetiredException, 404, not_found_error, model_retired",
        "error_404_model_retired_no_replacement, ModelRetiredException, 404, not_found_error, model_retired",
        "error_404_task, NotFoundException, 404, not_found_error, resource_not_found",
        "error_400, BadRequestException, 400, invalid_request_error, invalid_parameter",
        "error_400_library_not_open, BadRequestException, 400, invalid_request_error, invalid_parameter",
        "error_400_library_not_eligible, BadRequestException, 400, invalid_request_error, invalid_parameter",
        "error_402_max_cost_estimate, MaxCostEstimateExceededException, 402, billing_error, max_cost_estimate_exceeded",
        "error_429, RateLimitException, 429, rate_limit_error, concurrency_limit_exceeded",
        "error_429_queue_full, QueueFullException, 429, rate_limit_error, queue_full",
        "error_409_not_cancellable, TaskNotCancellableException, 409, conflict_error, task_not_cancellable",
        "error_503, ServiceUnavailableException, 503, api_error, service_unavailable",
        "error_messages_404, NotFoundException, 404, not_found_error, model_not_found",
    })
    void recordedErrors(String fixture, String cls, int status, String type, String code) {
        try (Server s = new Server((r, i) -> Reply.of(fixture))) {
            ApiException e = assertThrows(ApiException.class, () -> Support.client(s).account().retrieve());
            assertEquals(cls, e.getClass().getSimpleName());
            assertInstanceOf(VberException.class, e);
            assertEquals(status, e.status());
            assertEquals(type, e.type());
            assertEquals(code, e.code());
            assertEquals(((Map<?, ?>) ((Map<?, ?>) Support.fixture(fixture).get("response")).get("headers")).get("X-Request-Id"), e.requestId());
        }
    }

    @Test
    void everyCatalogueCodeMaps() throws Exception {
        JsonNode spec = Support.JSON.readTree(Files.readString(Support.ROOT.resolve("spec/openapi.json")));
        Map<Integer, Class<?>> byStatus = Map.ofEntries(Map.entry(400, BadRequestException.class), Map.entry(401, AuthenticationException.class),
                Map.entry(402, BillingException.class), Map.entry(403, PermissionDeniedException.class), Map.entry(404, NotFoundException.class),
                Map.entry(409, ConflictException.class), Map.entry(422, UnprocessableEntityException.class), Map.entry(429, RateLimitException.class),
                Map.entry(500, InternalServerException.class), Map.entry(502, GenerationFailedException.class),
                Map.entry(503, ServiceUnavailableException.class), Map.entry(504, GatewayTimeoutException.class));
        Map<String, Class<?>> special = Map.of("max_cost_estimate_exceeded", MaxCostEstimateExceededException.class, "idempotency_key_reused", IdempotencyKeyReusedException.class,
                "content_rejected", ContentRejectedException.class, "input_unprocessable", InputUnprocessableException.class,
                "task_not_cancellable", TaskNotCancellableException.class, "queue_full", QueueFullException.class,
                "model_retired", ModelRetiredException.class);
        int n = 0;
        for (JsonNode row : spec.get("x-error-catalog")) {
            for (JsonNode code : row.get("codes")) {
                String body = "{\"error\":{\"type\":\"" + row.get("type").asText() + "\",\"code\":\"" + code.asText() + "\",\"message\":\"m\",\"request_id\":\"req_x\"}}";
                for (ApiException e : new ApiException[] {Errors.make(row.get("status").asInt(), body, null), Errors.make(null, body, null)}) {
                    assertInstanceOf(byStatus.get(row.get("status").asInt()), e, code.asText());
                    if (special.containsKey(code.asText())) {
                        assertInstanceOf(special.get(code.asText()), e, code.asText());
                    }
                }
                n++;
            }
        }
        assertEquals(30, n);
        assertInstanceOf(BillingException.class, Errors.make(402, "{\"error\":{\"code\":\"new\",\"message\":\"x\"}}", null));
        ApiException teapot = Errors.make(418, "teapot", null);
        assertSame(ApiException.class, teapot.getClass());
        assertEquals("418 teapot", teapot.getMessage());
    }

    @ParameterizedTest
    @CsvSource({"error_404_model_retired, seedance-2-5", "error_404_model_retired_no_replacement,"})
    void modelRetiredNamesWhenAndWhatReplacesIt(String fixture, String replacement) {
        try (Server s = new Server((r, i) -> Reply.of(fixture))) {
            VberClient c = Support.client(s, new java.util.ArrayList<>(), b -> b.maxRetries(2));
            NotFoundException nf = assertThrows(NotFoundException.class,
                    () -> c.tasks().create(TaskCreateParams.of("seedance-1-0-pro-fast", Map.of())));
            ModelRetiredException e = assertInstanceOf(ModelRetiredException.class, nf);
            assertEquals(Long.valueOf(1799625600L), e.retiredAt());
            assertEquals(replacement, e.replacement());
            assertTrue(e.details().containsKey("replacement"));
            assertTrue(e.getMessage().contains("was retired on 2027-01-11"));
            assertEquals(1, s.calls.size(), "a 404 is not retried");
        }
        ApiException bare = Errors.make(404, "{\"error\":{\"type\":\"not_found_error\",\"code\":\"model_retired\",\"message\":\"m\"}}", null);
        ModelRetiredException e = assertInstanceOf(ModelRetiredException.class, bare);
        assertSame(null, e.retiredAt());
        assertSame(null, e.replacement());
    }

    @Test
    void modelsCoverSchemas() throws Exception {
        JsonNode schemas = Support.JSON.readTree(Files.readString(Support.ROOT.resolve("spec/openapi.json"))).get("schemas");
        Map<String, Class<?>> map = Map.ofEntries(Map.entry("Quote", Quote.class), Map.entry("TaskError", TaskError.class), Map.entry("Task", Task.class),
                Map.entry("TaskList", TaskList.class), Map.entry("ChatCompletion", ChatCompletion.class), Map.entry("ChatUsage", ChatUsage.class),
                Map.entry("ChatCompletionChunk", ChatCompletionChunk.class), Map.entry("EmbeddingsResponse", EmbeddingsResponse.class),
                Map.entry("ImagesResponse", ImagesResponse.class), Map.entry("TranscriptionResponse", TranscriptionResponse.class),
                Map.entry("PriceItem", PriceItem.class), Map.entry("ModelPricing", ModelPricing.class), Map.entry("Model", Model.class),
                Map.entry("ModelDetail", ModelDetail.class), Map.entry("ModelList", ModelList.class), Map.entry("Account", Account.class),
                Map.entry("ConcurrencyCategoryPool", Account.Pool.class), Map.entry("ConcurrencyModelPool", Account.Pool.class),
                Map.entry("ConcurrencyNextTier", Account.NextTier.class),
                Map.entry("File", FileObject.class), Map.entry("FileMedia", FileMedia.class), Map.entry("FileList", FileList.class),
                Map.entry("FileDeleted", FileDeleted.class), Map.entry("FileUsage", FileUsage.class),
                Map.entry("Video", Video.class), Map.entry("VideoList", VideoList.class),
                Map.entry("VideoDeleted", VideoDeleted.class), Map.entry("TaskEvent", WebhookEvent.class));
        for (Map.Entry<String, Class<?>> e : map.entrySet()) {
            Set<String> names = new HashSet<>();
            for (Field f : e.getValue().getDeclaredFields()) {
                com.fasterxml.jackson.annotation.JsonProperty jp = f.getAnnotation(com.fasterxml.jackson.annotation.JsonProperty.class);
                names.add(jp != null ? jp.value() : PropertyNamingStrategies.SnakeCaseStrategy.INSTANCE.translate(f.getName()));
            }
            Iterator<String> props = schemas.get(e.getKey()).get("properties").fieldNames();
            while (props.hasNext()) {
                String p = props.next();
                assertTrue(names.contains(p), e.getValue().getSimpleName() + " lacks " + p + " of " + e.getKey());
            }
        }
    }

    /**
     * Every request schema of the contract that takes max_cost_estimate maps to the params builder the SDK
     * sends it with, and that builder is billable: a new billable operation fails here until it is.
     */
    @Test
    void everyBillableRequestTakesMaxCostEstimate() throws Exception {
        JsonNode schemas = Support.JSON.readTree(Files.readString(Support.ROOT.resolve("spec/openapi.json"))).get("schemas");
        Map<String, Class<?>> params = new java.util.HashMap<>(Map.ofEntries(
                Map.entry("ChatCompletionRequest", ChatCompletionParams.class), Map.entry("EmbeddingsRequest", EmbeddingParams.class),
                Map.entry("ImageGenerationRequest", ImageGenerateParams.class), Map.entry("ImageEditRequest", ImageEditParams.class),
                Map.entry("ImageEditMultipartRequest", ImageEditParams.class), Map.entry("SpeechRequest", SpeechParams.class),
                Map.entry("TranscriptionRequest", TranscriptionParams.class), Map.entry("TaskCreateRequest", TaskCreateParams.class),
                Map.entry("MessageCreateRequest", MessageParams.class), Map.entry("ResponseCreateRequest", ResponseParams.class),
                Map.entry("VideoCreateRequest", VideoCreateParams.class), Map.entry("VideoCreateMultipartRequest", VideoCreateParams.class),
                // POST /v1/videos/generations is an alias of POST /v1/tasks; the SDK sends tasks().create.
                Map.entry("VideoGenerationRequest", TaskCreateParams.class)));
        Iterator<Map.Entry<String, JsonNode>> it = schemas.fields();
        while (it.hasNext()) {
            Map.Entry<String, JsonNode> e = it.next();
            JsonNode props = e.getValue().get("properties");
            if (props == null || !props.has("max_cost_estimate") || !e.getKey().endsWith("Request")) {
                continue;
            }
            Class<?> p = params.remove(e.getKey());
            assertNotNull(p, "request schema " + e.getKey() + " takes max_cost_estimate: map it to its params");
            assertTrue(BillableParams.class.isAssignableFrom(p), p.getSimpleName() + " is not BillableParams (" + e.getKey() + ")");
        }
        assertTrue(params.isEmpty(), "no longer take max_cost_estimate: " + params.keySet());
    }
}
