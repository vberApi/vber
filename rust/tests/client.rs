mod common;

use std::time::{Duration, Instant};

use common::*;
use serde_json::json;
use vber::{
    ChatCompletionParams, Client, ConcurrencySlots, ErrorKind, RequestOptions, TaskCreateParams,
};

/// Run by `environment_and_base_url` in a child process with the environment it sets (changing the
/// environment of this multi-threaded process would race the other tests).
#[test]
#[ignore = "run by environment_and_base_url"]
fn env_probe() {
    match std::env::var("PROBE").unwrap().as_str() {
        "key" => {
            let c = Client::new().unwrap();
            assert_eq!(c.base_url(), "https://gw.example");
            // An empty base URL is unset; an explicit empty key overrides the environment.
            let c = Client::builder().base_url("").build().unwrap();
            assert_eq!(c.base_url(), "https://gw.example");
            let err = Client::builder().api_key("").build().unwrap_err();
            assert!(err.to_string().contains("missing API key"), "{err}");
        }
        "missing" => {
            let err = Client::new().unwrap_err();
            assert!(err.to_string().contains("missing API key"), "{err}");
            Client::builder().anonymous().build().unwrap();
        }
        p => panic!("probe {p}"),
    }
}

#[test]
fn environment_and_base_url() {
    let run = |probe: &str, key: &str| {
        let out = std::process::Command::new(std::env::current_exe().unwrap())
            .args(["--exact", "env_probe", "--ignored", "--quiet"])
            .env("PROBE", probe)
            .env("VBER_API_KEY", key)
            .env("VBER_BASE_URL", "https://gw.example/v1/")
            .output()
            .unwrap();
        assert!(
            out.status.success(),
            "{probe}: {}",
            String::from_utf8_lossy(&out.stdout)
        );
    };
    run("key", "sk-vb-from-env");
    run("missing", "");
    let err = Client::builder()
        .api_key("k")
        .base_url("ftp://x")
        .build()
        .unwrap_err();
    assert!(err.to_string().contains("invalid base URL"), "{err}");
}

#[tokio::test]
async fn retiring_model() {
    let s = Server::start(|_, i| {
        Reply::fixture(if i == 0 {
            "model_deprecated"
        } else {
            "model_retrieve"
        })
    })
    .await;
    let c = Client::builder()
        .anonymous()
        .base_url(&s.url)
        .build()
        .unwrap();
    let m = c.models().get("seedance-1-0-pro-fast", None).await.unwrap();
    assert_eq!(m.status, "deprecated");
    assert_eq!(m.retires_at, Some(1799625600));
    assert_eq!(m.replacement.as_deref(), Some("seedance-2-5"));
    // Both are absent for a model that is not being retired.
    let m = c.models().get("seedance-1-0-pro-fast", None).await.unwrap();
    assert_eq!((m.retires_at, m.replacement.as_deref()), (None, None));
}

#[tokio::test]
async fn anonymous_catalogue() {
    let s = Server::fixture("models_list").await;
    let c = Client::builder()
        .anonymous()
        .base_url(&s.url)
        .build()
        .unwrap();
    let list = c
        .models()
        .list(vber::ModelListParams {
            modality: Some("video".into()),
            locale: Some("zh-TW".into()),
            ..Default::default()
        })
        .await
        .unwrap();
    assert!(!list.data.is_empty());
    assert_eq!(s.call(0).header("authorization"), "");
    assert_eq!(s.call(0).query("modality"), Some("video"));
    assert_eq!(s.call(0).query("locale"), Some("zh-TW"));
}

#[tokio::test]
async fn headers_meta_and_idempotency() {
    let s = Server::start(|r, _| {
        Reply::fixture(if r.path == "/v1/account" {
            "account"
        } else {
            "chat_completion"
        })
    })
    .await;
    let c = s.client().header("X-Trace", "abc").build().unwrap();
    let acct = c.account().get().await.unwrap();
    let h = s.call(0);
    assert_eq!(h.header("authorization"), format!("Bearer {TEST_KEY}"));
    assert!(
        h.header("user-agent")
            .starts_with(&format!("vber-sdk-rust/{}", vber::VERSION)),
        "{}",
        h.header("user-agent")
    );
    assert_eq!(h.header("x-trace"), "abc");
    assert_eq!(h.header("idempotency-key"), "");
    let meta = acct.meta();
    assert_eq!(
        meta.request_id.as_deref(),
        Some(
            Reply::fixture("account")
                .fixture_header("X-Request-Id")
                .as_str()
        )
    );
    assert_eq!(meta.rate_limit.unwrap().limit, 3000);
    assert!(meta.concurrency.is_none());
    assert_eq!(acct.object, "account");
    let cats: Vec<&str> = acct
        .concurrency
        .categories
        .iter()
        .map(|p| p.category.as_str())
        .collect();
    assert_eq!(cats, ["text", "image", "video", "audio", "embedding"]);
    assert!(
        acct.concurrency
            .categories
            .iter()
            .all(|p| p.limit.is_some() && p.model.is_none())
    );
    assert_eq!(acct.concurrency.window_days, 28);
    let raw: serde_json::Value = serde_json::from_slice(acct.raw_json()).unwrap();
    assert_eq!(raw["object"], "account");

    let mut extra = vber::Extra::new();
    extra.insert("seed_hint".into(), json!(7));
    extra.insert("model".into(), json!("loses to the named field"));
    let r = c
        .chat()
        .completions()
        .create(ChatCompletionParams {
            model: "dev-chat".into(),
            messages: msgs(),
            temperature: Some(0.2),
            extra,
            ..Default::default()
        })
        .await
        .unwrap();
    let k1 = s.call(1).header("idempotency-key").to_string();
    assert!(k1.starts_with("sdk-") && k1.len() == 40, "{k1}");
    assert_eq!(r.meta().idempotency_key.as_deref(), Some(k1.as_str()));
    assert_eq!(r.meta().cost.as_deref(), Some("0.0001"));
    assert_eq!(
        r.meta().concurrency,
        Some(ConcurrencySlots {
            limit: 50,
            remaining: 49
        })
    );
    let body = s.call(1).json();
    assert_eq!(
        (
            body["temperature"].clone(),
            body["seed_hint"].clone(),
            body["model"].clone()
        ),
        (json!(0.2), json!(7), json!("dev-chat"))
    );

    c.chat()
        .completions()
        .with_options(RequestOptions::new().idempotency_key("order-42"))
        .create(ChatCompletionParams {
            model: "dev-chat".into(),
            messages: msgs(),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(s.call(2).header("idempotency-key"), "order-42");
}

#[tokio::test]
async fn retry_503_same_key() {
    let s = Server::start(|_, i| {
        Reply::fixture(if i == 0 {
            "error_503"
        } else {
            "chat_completion"
        })
    })
    .await;
    let c = s.client().max_retries(2).build().unwrap();
    let start = Instant::now();
    c.chat()
        .completions()
        .create(ChatCompletionParams {
            model: "m".into(),
            messages: msgs(),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(s.count(), 2);
    assert!(
        start.elapsed() >= Duration::from_millis(900),
        "{:?}",
        start.elapsed()
    );
    assert_eq!(
        s.call(0).header("idempotency-key"),
        s.call(1).header("idempotency-key")
    );
}

#[tokio::test]
async fn long_retry_after_is_returned() {
    let s = Server::start(|_, _| Reply::fixture("error_429").header("Retry-After", "120")).await;
    let c = s.client().max_retries(2).build().unwrap();
    let err = c
        .tasks()
        .create(TaskCreateParams {
            model: "m".into(),
            ..Default::default()
        })
        .await
        .unwrap_err();
    let e = err.api().expect("an API error");
    assert!(e.is(ErrorKind::RateLimit));
    assert_eq!(e.retry_after, Some(Duration::from_secs(120)));
    let d = e.details.as_ref().unwrap();
    assert_eq!(
        (d.limit, d.category.as_deref(), d.model.as_deref()),
        (5, Some("text"), None)
    );
    assert_eq!(s.count(), 1);
}

#[tokio::test]
async fn conflict_retries() {
    let s = Server::fixture("error_409_not_cancellable").await;
    let err = s
        .client()
        .max_retries(2)
        .build()
        .unwrap()
        .tasks()
        .cancel("task_1")
        .await
        .unwrap_err();
    assert!(err.is(ErrorKind::TaskNotCancellable) && err.is(ErrorKind::Conflict));
    assert_eq!(s.count(), 1);

    let busy = Server::start(|_, i| {
        if i == 0 {
            let e = json!({"error": {"type": "conflict_error", "code": "request_in_progress", "message": "m", "request_id": "req_x"}});
            return Reply::json(409, &e).header("Retry-After", "0");
        }
        Reply::fixture("task_create")
    })
    .await;
    busy.client()
        .max_retries(2)
        .build()
        .unwrap()
        .tasks()
        .create(TaskCreateParams {
            model: "m".into(),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(busy.count(), 2);
    assert_eq!(
        busy.call(0).header("idempotency-key"),
        busy.call(1).header("idempotency-key")
    );
}

#[tokio::test]
async fn pool_refusals() {
    let zero = Server::start(|_, _| {
        let e = json!({"error": {"type": "rate_limit_error", "code": "concurrency_limit_exceeded", "message": "m", "request_id": "req_x",
            "details": {"limit": 0, "in_use": 0, "category": "video", "model": "m"}}});
        Reply::json(429, &e).header("Retry-After", "0")
    })
    .await;
    let err = zero
        .client()
        .max_retries(2)
        .build()
        .unwrap()
        .tasks()
        .create(TaskCreateParams {
            model: "m".into(),
            ..Default::default()
        })
        .await;
    assert!(err.unwrap_err().is(ErrorKind::RateLimit));
    assert_eq!(zero.count(), 1, "a pool whose limit is 0 is not retried");

    let busy = Server::start(|_, i| {
        if i == 0 {
            Reply::fixture("error_429").header("Retry-After", "0")
        } else {
            Reply::fixture("chat_completion")
        }
    })
    .await;
    let c = busy.client().max_retries(2).build().unwrap();
    c.chat()
        .completions()
        .create(ChatCompletionParams {
            model: "m".into(),
            messages: msgs(),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(busy.count(), 2, "a full pool is retried");

    // The limit-0 rule holds whatever the status carrying it.
    let zero503 = Server::start(|_, _| {
        let e = json!({"error": {"type": "rate_limit_error", "code": "concurrency_limit_exceeded", "message": "m", "request_id": "req_x",
            "details": {"limit": 0, "in_use": 0}}});
        Reply::json(503, &e).header("Retry-After", "0")
    })
    .await;
    let _ = zero503
        .client()
        .max_retries(2)
        .build()
        .unwrap()
        .account()
        .get()
        .await;
    assert_eq!(zero503.count(), 1);

    let full = Server::fixture("error_429_queue_full").await;
    let c = full.client().max_retries(2).build().unwrap();
    let err = c
        .tasks()
        .create(TaskCreateParams {
            model: "seedance-1-0-pro-fast".into(),
            ..Default::default()
        })
        .await
        .unwrap_err();
    let e = err.api().unwrap();
    assert!(e.is(ErrorKind::QueueFull) && e.is(ErrorKind::RateLimit));
    assert_eq!(e.retry_after, Some(Duration::from_secs(90)));
    assert_eq!(full.count(), 1);
    let d = e.details.as_ref().unwrap();
    assert_eq!(
        (
            d.category.as_deref(),
            d.model.as_deref(),
            d.limit,
            d.in_use,
            d.queued,
            d.queue_limit
        ),
        (
            Some("video"),
            Some("seedance-1-0-pro-fast"),
            2,
            2,
            Some(100),
            Some(100)
        )
    );
}

#[tokio::test]
async fn retries_exhausted_and_400_not_retried() {
    let s = Server::start(|_, _| Reply::fixture("error_503").header("Retry-After", "0")).await;
    let err = s
        .client()
        .max_retries(2)
        .build()
        .unwrap()
        .account()
        .get()
        .await
        .unwrap_err();
    assert!(err.is(ErrorKind::ServiceUnavailable) && err.is(ErrorKind::Server));
    assert_eq!(s.count(), 3);

    let b = Server::fixture("error_400").await;
    let err = b
        .client()
        .max_retries(2)
        .build()
        .unwrap()
        .tasks()
        .create(TaskCreateParams {
            model: "m".into(),
            ..Default::default()
        })
        .await;
    assert_eq!(
        err.unwrap_err().api().unwrap().param.as_deref(),
        Some("duration")
    );
    assert_eq!(b.count(), 1);
}

#[tokio::test]
async fn connection_errors_and_timeouts() {
    let c = Client::builder()
        .api_key("k")
        .base_url("http://127.0.0.1:1")
        .max_retries(1)
        .build()
        .unwrap();
    let err = c.account().get().await.unwrap_err();
    assert!(err.is_connection() && !err.is_timeout(), "{err}");

    // No limit (Duration::MAX) and an unset per-call timeout (zero) both mean: do not cut the call.
    let ok =
        Server::start(|_, _| Reply::fixture("account").delayed(Duration::from_millis(50))).await;
    ok.client()
        .timeout(Duration::MAX)
        .build()
        .unwrap()
        .account()
        .get()
        .await
        .unwrap();
    let zero = ok.client().build().unwrap();
    zero.account()
        .with_options(RequestOptions::new().timeout(Duration::ZERO))
        .get()
        .await
        .unwrap();

    let s =
        Server::start(|_, _| Reply::fixture("account").delayed(Duration::from_millis(400))).await;
    let c = s
        .client()
        .timeout(Duration::from_millis(50))
        .build()
        .unwrap();
    let err = c.account().get().await.unwrap_err();
    assert!(err.is_timeout() && err.is_connection(), "{err}");
}

#[tokio::test]
async fn path_ids() {
    let s = Server::fixture("error_404_task").await;
    let c = s.client().build().unwrap();
    assert!(
        c.tasks()
            .get("a/b?c")
            .await
            .unwrap_err()
            .is(ErrorKind::NotFound)
    );
    assert!(
        s.call(0).path.ends_with("/v1/tasks/a/b?c"),
        "{}",
        s.call(0).path
    );
    assert!(matches!(
        c.tasks().get("").await.unwrap_err(),
        vber::Error::Invalid(_)
    ));
}
