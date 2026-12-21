//! The SDK against the API contract (`../spec/openapi.json`) and the recorded error fixtures.

mod common;

use std::collections::{BTreeMap, BTreeSet};

use common::*;
use reqwest::header::HeaderMap;
use serde::Serialize;
use serde_json::{Value, json};
use vber::*;

fn spec() -> Value {
    let path = concat!(env!("CARGO_MANIFEST_DIR"), "/../spec/openapi.json");
    serde_json::from_slice(&std::fs::read(path).unwrap()).unwrap()
}

#[tokio::test]
async fn recorded_errors() {
    let cases = [
        (
            "error_401",
            ErrorKind::Authentication,
            401,
            "invalid_api_key",
        ),
        (
            "error_404_model",
            ErrorKind::NotFound,
            404,
            "model_not_found",
        ),
        (
            "error_404_task",
            ErrorKind::NotFound,
            404,
            "resource_not_found",
        ),
        ("error_400", ErrorKind::BadRequest, 400, "invalid_parameter"),
        (
            "error_402_max_cost",
            ErrorKind::MaxCostExceeded,
            402,
            "max_cost_exceeded",
        ),
        (
            "error_429",
            ErrorKind::RateLimit,
            429,
            "concurrency_limit_exceeded",
        ),
        (
            "error_429_queue_full",
            ErrorKind::QueueFull,
            429,
            "queue_full",
        ),
        (
            "error_409_not_cancellable",
            ErrorKind::TaskNotCancellable,
            409,
            "task_not_cancellable",
        ),
        (
            "error_503",
            ErrorKind::ServiceUnavailable,
            503,
            "service_unavailable",
        ),
        (
            "error_messages_404",
            ErrorKind::NotFound,
            404,
            "model_not_found",
        ),
    ];
    for (name, kind, status, code) in cases {
        let s = Server::fixture(name).await;
        let err = s
            .client()
            .build()
            .unwrap()
            .account()
            .get()
            .await
            .unwrap_err();
        let e = err.api().unwrap_or_else(|| panic!("{name}: {err}"));
        assert!(e.is(kind), "{name}: {:?}", e.kind());
        assert_eq!((e.status, e.code.as_str()), (status, code), "{name}");
        assert_eq!(
            e.request_id.as_deref(),
            Some(Reply::fixture(name).fixture_header("X-Request-Id").as_str()),
            "{name}"
        );
        assert!(err.to_string().contains(code), "{name}: {err}");
    }
}

#[test]
fn every_catalogue_code_maps() {
    use ErrorKind::*;
    let by_status = BTreeMap::from([
        (400, BadRequest),
        (401, Authentication),
        (402, Billing),
        (403, PermissionDenied),
        (404, NotFound),
        (409, Conflict),
        (422, Unprocessable),
        (429, RateLimit),
        (500, Internal),
        (502, GenerationFailed),
        (503, ServiceUnavailable),
        (504, GatewayTimeout),
    ]);
    let special = BTreeMap::from([
        ("max_cost_exceeded", MaxCostExceeded),
        ("idempotency_key_reused", IdempotencyKeyReused),
        ("content_rejected", ContentRejected),
        ("input_unprocessable", InputUnprocessable),
        ("task_not_cancellable", TaskNotCancellable),
        ("queue_full", QueueFull),
    ]);
    let mut n = 0;
    for row in spec()["x-error-catalog"].as_array().unwrap() {
        let status = row["status"].as_u64().unwrap() as u16;
        for code in row["codes"].as_array().unwrap() {
            let code = code.as_str().unwrap();
            let body = json!({"error": {"type": row["type"], "code": code, "message": "m", "request_id": "req_x"}}).to_string();
            // Status 0: an error event inside a stream, classified by its code alone.
            for e in [
                ApiError::from_response(status, body.clone(), HeaderMap::new()),
                ApiError::from_response(0, body.clone(), HeaderMap::new()),
            ] {
                assert!(
                    e.is(by_status[&status]),
                    "{code}: {:?} is not {:?}",
                    e.kind(),
                    by_status[&status]
                );
                if let Some(sp) = special.get(code) {
                    assert!(e.is(*sp), "{code}: not {sp:?}");
                }
                assert_eq!(e.is(Server), status >= 500, "{code}");
            }
            n += 1;
        }
    }
    assert_eq!(n, 29, "catalogue codes");
    assert!(
        ApiError::from_response(
            402,
            r#"{"error":{"code":"new","message":"x"}}"#,
            HeaderMap::new()
        )
        .is(Billing),
        "status fallback"
    );
    let teapot = ApiError::from_response(418, "teapot", HeaderMap::new());
    assert_eq!(teapot.message, "teapot");
    assert!(!teapot.is(Server));
}

fn keys<T: Serialize>(v: &T) -> BTreeSet<String> {
    match serde_json::to_value(v).unwrap() {
        Value::Object(m) => m.into_iter().map(|(k, _)| k).collect(),
        other => panic!("not an object: {other}"),
    }
}

/// Every property of a schema has a field: response types serialize every field (no skipping),
/// request types are filled in so that none is skipped.
#[test]
fn models_cover_schemas() {
    let s = String::from;
    let task_create = TaskCreateParams {
        model: s("m"),
        input: json!({"prompt": "x"}),
        webhook_url: Some(s("https://example.com/hook")),
        metadata: BTreeMap::from([(s("k"), s("v"))]),
        user: Some(s("u")),
        max_cost: Some(s("1.0000")),
        extra: Extra::new(),
    };
    let video_create = VideoCreateParams {
        model: s("m"),
        prompt: Some(s("p")),
        seconds: Some(s("4")),
        size: Some(s("1280x720")),
        input_reference: Some(json!("https://example.com/a.png")),
        input_reference_file: None,
        webhook_url: Some(s("https://example.com/hook")),
        metadata: BTreeMap::from([(s("k"), s("v"))]),
        user: Some(s("u")),
        max_cost: Some(s("1.0000")),
        extra: Extra::new(),
    };
    let file_create = FileCreateParams {
        filename: s("a.png"),
        content_type: s("image/png"),
        size: 1,
        sha256: Some(s("00")),
    };
    let mut message = ChatMessage::assistant("x");
    message.name = Some(s("n"));
    message.tool_call_id = Some(s("call_1"));
    message.tool_calls = vec![ChatToolCall::default()];

    let models: Vec<(&str, BTreeSet<String>)> = vec![
        ("Quote", keys(&Quote::default())),
        ("TaskError", keys(&TaskError::default())),
        ("Task", keys(&Task::default())),
        ("TaskList", keys(&TaskList::default())),
        ("ChatCompletion", keys(&ChatCompletion::default())),
        ("ChatUsage", keys(&ChatUsage::default())),
        ("ChatCompletionChunk", keys(&ChatCompletionChunk::default())),
        ("ChatToolCall", keys(&ChatToolCall::default())),
        ("EmbeddingsResponse", keys(&EmbeddingsResponse::default())),
        ("ImagesResponse", keys(&ImagesResponse::default())),
        (
            "TranscriptionResponse",
            keys(&TranscriptionResponse::default()),
        ),
        ("PriceItem", keys(&PriceItem::default())),
        ("ModelPricing", keys(&ModelPricing::default())),
        ("Model", keys(&Model::default())),
        ("ModelDetail", keys(&ModelDetail::default())),
        ("ModelExample", keys(&ModelExample::default())),
        ("ModelList", keys(&ModelList::default())),
        ("Account", keys(&Account::default())),
        ("ConcurrencyCategoryPool", keys(&ConcurrencyPool::default())),
        ("ConcurrencyModelPool", keys(&ConcurrencyPool::default())),
        ("ConcurrencyNextTier", keys(&ConcurrencyNextTier::default())),
        ("File", keys(&File::default())),
        ("Video", keys(&Video::default())),
        ("VideoList", keys(&VideoList::default())),
        ("VideoDeleted", keys(&VideoDeleted::default())),
        ("TaskEvent", keys(&WebhookEvent::default())),
        ("ChatMessage", keys(&message)),
        ("TaskCreateRequest", keys(&task_create)),
        ("FileCreateRequest", keys(&file_create)),
        ("VideoCreateRequest", keys(&video_create)),
    ];
    let spec = spec();
    let mut missing = Vec::new();
    for (schema, fields) in &models {
        let props = spec["schemas"][schema]["properties"].as_object();
        let props = props.unwrap_or_else(|| panic!("schema {schema} missing from the spec"));
        assert!(!props.is_empty(), "schema {schema} has no properties");
        for p in props.keys() {
            if p != "dry_run" && !fields.contains(p) {
                missing.push(format!("{schema}.{p}"));
            }
        }
    }
    assert!(
        missing.is_empty(),
        "properties without a field: {missing:?}"
    );
}

/// Every request schema of the contract that takes `max_cost` is sent by a params type with a
/// `max_cost` field: a new billable operation fails here until it is mapped (and the mapping only
/// compiles when its params type has the field).
#[test]
fn every_billable_request_takes_max_cost() {
    fn cap<T>(set: impl Fn(&mut T), mut p: T) -> T {
        set(&mut p);
        p
    }
    let m = || Some(String::from("1.0000"));
    let mapped: BTreeMap<&str, bool> = BTreeMap::from([
        (
            "ChatCompletionRequest",
            cap(
                |p: &mut ChatCompletionParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        (
            "EmbeddingsRequest",
            cap(
                |p: &mut EmbeddingParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        (
            "ImageGenerationRequest",
            cap(
                |p: &mut ImageGenerateParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        (
            "ImageEditRequest",
            cap(
                |p: &mut ImageEditParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        (
            "ImageEditMultipartRequest",
            cap(
                |p: &mut ImageEditParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        (
            "SpeechRequest",
            cap(|p: &mut SpeechParams| p.max_cost = m(), Default::default())
                .max_cost
                .is_some(),
        ),
        (
            "TranscriptionRequest",
            cap(
                |p: &mut TranscriptionParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        (
            "TaskCreateRequest",
            cap(
                |p: &mut TaskCreateParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        (
            "MessageCreateRequest",
            cap(|p: &mut MessageParams| p.max_cost = m(), Default::default())
                .max_cost
                .is_some(),
        ),
        (
            "ResponseCreateRequest",
            cap(
                |p: &mut ResponseParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        (
            "VideoCreateRequest",
            cap(
                |p: &mut VideoCreateParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        (
            "VideoCreateMultipartRequest",
            cap(
                |p: &mut VideoCreateParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
        // POST /v1/videos/generations is an alias of POST /v1/tasks; the SDK sends tasks().create.
        (
            "VideoGenerationRequest",
            cap(
                |p: &mut TaskCreateParams| p.max_cost = m(),
                Default::default(),
            )
            .max_cost
            .is_some(),
        ),
    ]);
    let spec = spec();
    let billable: BTreeSet<&str> = spec["schemas"]
        .as_object()
        .unwrap()
        .iter()
        .filter(|(name, s)| name.ends_with("Request") && s["properties"].get("max_cost").is_some())
        .map(|(name, _)| name.as_str())
        .collect();
    let known: BTreeSet<&str> = mapped.keys().copied().collect();
    assert_eq!(
        billable, known,
        "request schemas taking max_cost vs the params types mapped here"
    );
}
