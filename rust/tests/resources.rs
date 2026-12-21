mod common;

use std::sync::{Arc, Mutex};
use std::time::Duration;

use common::*;
use serde_json::{Value, json};
use vber::*;

#[tokio::test]
async fn chat_sync_and_stream() {
    let s = Server::start(|r, _| {
        Reply::fixture(if r.header("accept") == "text/event-stream" {
            "chat_stream"
        } else {
            "chat_completion"
        })
    })
    .await;
    let c = s.client().build().unwrap();
    let chat = c.chat().completions();
    let p = || ChatCompletionParams {
        model: "dev-chat".into(),
        messages: msgs(),
        ..Default::default()
    };
    let out = chat.create(p()).await.unwrap();
    assert_eq!(Some(&out.usage.cost), out.meta().cost.as_ref());
    assert_eq!(out.choices[0].finish_reason, "stop");

    let mut stream = chat.create_stream(p()).await.unwrap();
    assert_eq!(s.call(1).json()["stream"], json!(true));
    let mut text = String::new();
    while let Some(chunk) = stream.next().await {
        if let Some(t) = chunk
            .unwrap()
            .choices
            .first()
            .and_then(|c| c.delta.content.clone())
        {
            text.push_str(&t);
        }
    }
    assert!(!text.is_empty());
    let usage = stream.usage().cloned().expect("the final usage");
    assert_eq!(usage.cost, "0.0001");

    let final_completion = chat
        .create_stream(p())
        .await
        .unwrap()
        .final_completion()
        .await
        .unwrap();
    assert_eq!(final_completion.choices[0].message.text(), text);
    assert_eq!(final_completion.usage.total_tokens, usage.total_tokens);
}

#[tokio::test]
async fn stream_error_event() {
    let sse = "data: {\"id\":\"req_1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hi\"},\"finish_reason\":null}]}\n\n\
               data: {\"error\":{\"type\":\"api_error\",\"code\":\"generation_failed\",\"message\":\"Generation failed.\",\"request_id\":\"req_1\"}}\n\ndata: [DONE]\n\n";
    let s = Server::start(move |_, _| {
        Reply {
            status: 200,
            body: sse.as_bytes().to_vec(),
            ..Reply::default()
        }
        .header("Content-Type", "text/event-stream")
    })
    .await;
    let c = s.client().build().unwrap();
    let mut stream = c
        .chat()
        .completions()
        .create_stream(ChatCompletionParams {
            model: "m".into(),
            messages: msgs(),
            ..Default::default()
        })
        .await
        .unwrap();
    let mut n = 0;
    let mut last = None;
    while let Some(item) = stream.next().await {
        match item {
            Ok(_) => n += 1,
            Err(e) => last = Some(e),
        }
    }
    let err = last.expect("the error event");
    assert_eq!(n, 1);
    assert!(err.is(ErrorKind::GenerationFailed) && err.is(ErrorKind::Server));
    assert_eq!(err.api().unwrap().status, 0);
}

#[tokio::test]
async fn messages_and_responses() {
    let s = Server::start(|r, _| {
        Reply::fixture(match (r.path.as_str(), r.header("accept")) {
            ("/v1/messages", "text/event-stream") => "messages_stream",
            ("/v1/messages", _) => "messages_create",
            _ => "responses_create",
        })
    })
    .await;
    let c = s.client().build().unwrap();
    let p = || MessageParams {
        model: "dev-chat".into(),
        max_tokens: 64,
        messages: vec![json!({"role": "user", "content": "hi"})],
        ..Default::default()
    };
    let m = c.messages().create(p()).await.unwrap();
    assert_eq!(m.r#type, "message");
    assert!(!m.text().is_empty());
    assert_eq!(m.usage.cost.as_ref(), m.meta().cost.as_ref());
    let mut st = c.messages().create_stream(p()).await.unwrap();
    let mut types = Vec::new();
    while let Some(ev) = st.next().await {
        types.push(ev.unwrap().r#type);
    }
    assert_eq!(types.first().map(String::as_str), Some("message_start"));
    assert_eq!(types.last().map(String::as_str), Some("message_stop"));
    let r = c
        .responses()
        .create(ResponseParams {
            model: "dev-chat".into(),
            input: json!("hi"),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(r.status, "completed");
    assert!(!r.output_text().is_empty());
}

#[tokio::test]
async fn quotes_send_dry_run() {
    let s = Server::fixture("chat_quote").await;
    let c = s.client().build().unwrap();
    let q = c
        .chat()
        .completions()
        .quote(ChatCompletionParams {
            model: "dev-chat".into(),
            messages: msgs(),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(q.object, "quote");
    assert!(!q.cost_estimate.is_empty());
    let input = json!({"prompt": "x"});
    let _ = c
        .tasks()
        .quote(TaskCreateParams {
            model: "v".into(),
            input,
            ..Default::default()
        })
        .await;
    let _ = c
        .images()
        .quote(ImageGenerateParams {
            model: "i".into(),
            prompt: "x".into(),
            ..Default::default()
        })
        .await;
    let _ = c
        .embeddings()
        .quote(EmbeddingParams {
            model: "e".into(),
            input: json!("x"),
            ..Default::default()
        })
        .await;
    let _ = c
        .audio()
        .speech()
        .quote(SpeechParams {
            model: "s".into(),
            input: "x".into(),
            voice: "v".into(),
            ..Default::default()
        })
        .await;
    let _ = c
        .videos()
        .quote(VideoCreateParams {
            model: "v".into(),
            prompt: Some("x".into()),
            ..Default::default()
        })
        .await;
    let _ = c
        .messages()
        .quote(MessageParams {
            model: "m".into(),
            max_tokens: 8,
            ..Default::default()
        })
        .await;
    let _ = c
        .responses()
        .quote(ResponseParams {
            model: "m".into(),
            input: json!("x"),
            ..Default::default()
        })
        .await;
    let want = [
        "/v1/chat/completions",
        "/v1/tasks",
        "/v1/images/generations",
        "/v1/embeddings",
        "/v1/audio/speech",
        "/v1/videos",
        "/v1/messages",
        "/v1/responses",
    ];
    for (i, p) in want.iter().enumerate() {
        assert_eq!(&s.call(i).path, p);
        assert_eq!(s.call(i).json()["dry_run"], json!(true), "{p}");
    }
}

#[tokio::test]
async fn quote_charge_basis_and_max_cost() {
    let s = Server::start(|r, _| {
        Reply::fixture(if r.path == "/v1/tasks" {
            "task_quote"
        } else {
            "chat_quote"
        })
    })
    .await;
    let c = s.client().build().unwrap();
    let q = c
        .tasks()
        .quote(TaskCreateParams {
            model: "v".into(),
            input: json!({"prompt": "x"}),
            max_cost: Some("5.0000".into()),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(q.charge_basis, "actual_usage");
    assert_eq!(q.max_cost.as_deref(), Some("5.0000"));
    let sent = s.call(0).json();
    assert_eq!(
        (sent["max_cost"].clone(), sent["dry_run"].clone()),
        (json!("5.0000"), json!(true))
    );
    let q = c
        .chat()
        .completions()
        .quote(ChatCompletionParams {
            model: "dev-chat".into(),
            messages: msgs(),
            ..Default::default()
        })
        .await
        .unwrap();
    assert!(q.max_cost.is_none());
    assert!(
        s.call(1).json().get("max_cost").is_none(),
        "an unset max_cost is not sent"
    );
}

#[tokio::test]
async fn max_cost_reaches_every_billable_call() {
    let s = Server::start(|r, _| {
        let stream = r.header("accept") == "text/event-stream";
        Reply::fixture(match r.path.as_str() {
            "/v1/audio/speech" => "speech",
            "/v1/audio/transcriptions" => "transcription",
            "/v1/embeddings" => "embeddings",
            "/v1/tasks" => "task_create",
            "/v1/videos" => "video_create",
            "/v1/responses" => "responses_create",
            "/v1/chat/completions" if stream => "chat_stream",
            "/v1/chat/completions" => "chat_completion",
            "/v1/messages" => "messages_create",
            _ => "image_generation",
        })
    })
    .await;
    let c = s.client().build().unwrap();
    let cap = || Some("0.5000".to_string());
    let file = || FileData::new("a.png", "image/png", &b"x"[..]);
    let chat = || ChatCompletionParams {
        model: "m".into(),
        messages: msgs(),
        max_cost: cap(),
        ..Default::default()
    };
    c.chat().completions().create(chat()).await.unwrap();
    c.chat()
        .completions()
        .create_stream(chat())
        .await
        .unwrap()
        .final_completion()
        .await
        .unwrap();
    c.embeddings()
        .create(EmbeddingParams {
            model: "e".into(),
            input: json!("x"),
            max_cost: cap(),
            ..Default::default()
        })
        .await
        .unwrap();
    c.images()
        .generate(ImageGenerateParams {
            model: "i".into(),
            prompt: "x".into(),
            max_cost: cap(),
            ..Default::default()
        })
        .await
        .unwrap();
    let edit = ImageEditParams {
        model: "i".into(),
        prompt: "x".into(),
        image: vec!["https://example.com/a.png".into()],
        max_cost: cap(),
        ..Default::default()
    };
    c.images().edit(edit).await.unwrap();
    c.images()
        .edit(ImageEditParams {
            model: "i".into(),
            prompt: "x".into(),
            image_files: vec![file()],
            max_cost: cap(),
            ..Default::default()
        })
        .await
        .unwrap();
    let audio = c
        .audio()
        .speech()
        .create(SpeechParams {
            model: "s".into(),
            input: "x".into(),
            voice: "v".into(),
            max_cost: cap(),
            ..Default::default()
        })
        .await
        .unwrap();
    audio.bytes().await.unwrap();
    c.audio()
        .transcriptions()
        .create(TranscriptionParams {
            model: "t".into(),
            file: file(),
            max_cost: cap(),
            ..Default::default()
        })
        .await
        .unwrap();
    c.tasks()
        .create(TaskCreateParams {
            model: "v".into(),
            input: json!({"prompt": "x"}),
            max_cost: cap(),
            ..Default::default()
        })
        .await
        .unwrap();
    c.videos()
        .create(VideoCreateParams {
            model: "v".into(),
            prompt: Some("x".into()),
            max_cost: cap(),
            ..Default::default()
        })
        .await
        .unwrap();
    let video = VideoCreateParams {
        model: "v".into(),
        prompt: Some("x".into()),
        input_reference_file: Some(file()),
        max_cost: cap(),
        ..Default::default()
    };
    c.videos().create(video).await.unwrap();
    let message = MessageParams {
        model: "m".into(),
        max_tokens: 8,
        messages: vec![json!({"role": "user", "content": "x"})],
        max_cost: cap(),
        ..Default::default()
    };
    c.messages().create(message).await.unwrap();
    c.responses()
        .create(ResponseParams {
            model: "m".into(),
            input: json!("x"),
            max_cost: cap(),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(s.count(), 13);
    for i in 0..s.count() {
        let call = s.call(i);
        if call
            .header("content-type")
            .starts_with("multipart/form-data")
        {
            assert!(
                call.body_text()
                    .contains("name=\"max_cost\"\r\n\r\n0.5000\r\n"),
                "{} multipart lacks max_cost",
                call.path
            );
        } else {
            assert_eq!(
                call.json()["max_cost"],
                json!("0.5000"),
                "{} JSON lacks max_cost",
                call.path
            );
        }
    }
}

#[tokio::test]
async fn max_cost_exceeded_is_typed_and_not_retried() {
    let s = Server::fixture("error_402_max_cost").await;
    let c = s.client().max_retries(2).build().unwrap();
    let err = c
        .images()
        .generate(ImageGenerateParams {
            model: "i".into(),
            prompt: "x".into(),
            max_cost: Some("0.0001".into()),
            ..Default::default()
        })
        .await
        .unwrap_err();
    let e = err.api().unwrap();
    assert!(e.is(ErrorKind::MaxCostExceeded) && e.is(ErrorKind::Billing));
    assert_eq!(
        (e.status, e.code.as_str(), e.param.as_deref()),
        (402, "max_cost_exceeded", Some("max_cost"))
    );
    assert_eq!(s.count(), 1);
}

#[tokio::test]
async fn embeddings_images_edit() {
    let s = Server::start(|r, _| {
        Reply::fixture(if r.path == "/v1/embeddings" {
            "embeddings"
        } else {
            "image_generation"
        })
    })
    .await;
    let c = s.client().build().unwrap();
    let e = c
        .embeddings()
        .create(EmbeddingParams {
            model: "dev-embedding".into(),
            input: json!("fox"),
            ..Default::default()
        })
        .await
        .unwrap();
    assert!(!e.vector(0).unwrap().is_empty());
    assert_eq!(Some(&e.usage.cost), e.meta().cost.as_ref());
    let img = c
        .images()
        .generate(ImageGenerateParams {
            model: "seedream-4-0".into(),
            prompt: "fox".into(),
            size: Some("1024x1024".into()),
            ..Default::default()
        })
        .await
        .unwrap();
    assert!(img.data[0].url.is_some());
    assert_eq!(Some(&img.cost), img.meta().cost.as_ref());
    c.images()
        .edit(ImageEditParams {
            model: "m".into(),
            prompt: "p".into(),
            image: vec!["https://example.com/a.png".into()],
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(
        s.call(2).json()["image"],
        json!("https://example.com/a.png")
    );
    let files = vec![
        FileData::new("a.png", "image/png", &[1u8][..]),
        FileData {
            data: vec![2u8].into(),
            ..Default::default()
        },
    ];
    let edit = ImageEditParams {
        model: "m".into(),
        prompt: "p".into(),
        n: Some(2),
        image_files: files,
        mask_file: Some(FileData {
            filename: Some("m.png".into()),
            data: vec![3u8].into(),
            ..Default::default()
        }),
        ..Default::default()
    };
    c.images().edit(edit).await.unwrap();

    // An extra named like an unset field is sent (multipart), and a set field wins over its extra.
    let mut extra = Extra::new();
    extra.insert("n".into(), json!(3));
    extra.insert("size".into(), json!("loses"));
    let edit = ImageEditParams {
        model: "m".into(),
        prompt: "p".into(),
        size: Some("512x512".into()),
        image_files: vec![FileData::new("a.png", "image/png", &[1u8][..])],
        extra,
        ..Default::default()
    };
    c.images().edit(edit).await.unwrap();
    let extra_body = s.call(4).body_text();
    assert!(
        extra_body.contains("name=\"n\"\r\n\r\n3\r\n"),
        "{extra_body}"
    );
    assert!(
        extra_body.contains("name=\"size\"\r\n\r\n512x512\r\n") && !extra_body.contains("loses"),
        "{extra_body}"
    );
    let call = s.call(3);
    let body = call.body_text();
    assert!(
        call.header("content-type")
            .starts_with("multipart/form-data")
    );
    assert_eq!(body.matches("name=\"image\"").count(), 2);
    assert!(
        body.contains("name=\"image\"; filename=\"image-2\""),
        "{body}"
    );
    assert!(
        body.contains("name=\"mask\"") && body.contains("name=\"n\"\r\n\r\n2"),
        "{body}"
    );
}

#[tokio::test]
async fn speech_and_transcription() {
    let s = Server::start(|r, _| {
        Reply::fixture(if r.path == "/v1/audio/speech" {
            "speech"
        } else {
            "transcription"
        })
    })
    .await;
    let c = s.client().build().unwrap();
    let audio = c
        .audio()
        .speech()
        .create(SpeechParams {
            model: "s".into(),
            input: "Hello".into(),
            voice: "v".into(),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(audio.content_type(), Some("audio/mpeg"));
    assert_eq!(audio.meta().cost.as_deref(), Some("0.0012"));
    assert_eq!(&audio.bytes().await.unwrap()[..3], b"ID3");
    let file = FileData {
        filename: Some("a.wav".into()),
        data: b"RIFF".to_vec().into(),
        ..Default::default()
    };
    let tr = c
        .audio()
        .transcriptions()
        .create(TranscriptionParams {
            model: "t".into(),
            language: Some("en".into()),
            file,
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(tr.text, "Red foxes hunt by sound.");
    let body = s.call(1).body_text();
    assert!(
        body.contains("filename=\"a.wav\"") && body.contains("name=\"language\""),
        "{body}"
    );
}

#[tokio::test]
async fn tasks_create_wait_list_cancel() {
    let list = fixture_body("task_list");
    let first_page = list.clone();
    let s = Server::start(move |r, _| match (r.method.as_str(), r.path.as_str()) {
        ("POST", "/v1/tasks") => Reply::fixture("task_create_wait"),
        (_, p) if p.ends_with("/cancel") => Reply::fixture("task_cancel"),
        _ if r.query("cursor").is_some() => Reply::json(
            200,
            &json!({"object": "list", "data": [first_page["data"][0]], "next_cursor": null}),
        ),
        _ => Reply::fixture("task_list"),
    })
    .await;
    let c = s.client().build().unwrap();
    let input = json!({"prompt": "x"});
    let task = c
        .tasks()
        .with_options(RequestOptions::new().wait(Duration::from_secs(90)))
        .create(TaskCreateParams {
            model: "seedance-1-0-pro-fast".into(),
            input,
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(s.call(0).header("prefer"), "wait=60");
    assert_eq!(task.status, TaskStatus::Succeeded);
    assert_eq!(task.cost.as_ref(), task.meta().cost.as_ref());

    let mut pages = c.tasks().list_all(TaskListParams {
        limit: Some(2),
        status: Some(TaskStatus::Succeeded),
        ..Default::default()
    });
    let mut ids = Vec::new();
    while let Some(t) = pages.next().await {
        ids.push(t.unwrap().id);
    }
    assert_eq!(ids.len(), 3);
    assert_eq!(s.call(2).query("cursor"), list["next_cursor"].as_str());
    assert_eq!(s.call(2).query("status"), Some("succeeded"));

    let ct = c.tasks().cancel("task_1").await.unwrap();
    assert_eq!(
        (s.call(3).method.as_str(), s.call(3).path.as_str()),
        ("POST", "/v1/tasks/task_1/cancel")
    );
    assert_eq!(ct.object, "task");
    assert_eq!(ct.status, TaskStatus::Canceled);
    assert_eq!(ct.cost.as_deref(), Some("0.0000"));
    assert!(
        ct.started_at.is_none() && ct.queue_position.is_none() && ct.queued_at.is_some(),
        "a canceled queued task is free and never started"
    );

    let nc = Server::fixture("error_409_not_cancellable").await;
    let c = nc.client().build().unwrap();
    let err = c.tasks().cancel("task_1").await.unwrap_err();
    assert!(err.is(ErrorKind::TaskNotCancellable));
    assert_eq!(
        err.api().unwrap().message,
        "This task has already started or finished and can no longer be canceled."
    );
    assert!(
        c.videos()
            .delete("task_1")
            .await
            .unwrap_err()
            .is(ErrorKind::TaskNotCancellable)
    );
}

fn seen_log() -> (Arc<Mutex<Vec<String>>>, impl FnMut(&Task) + Send + 'static) {
    let seen = Arc::new(Mutex::new(Vec::new()));
    let log = seen.clone();
    (seen, move |t: &Task| {
        let pos = t
            .queue_position
            .map(|p| p.to_string())
            .unwrap_or_else(|| "-".into());
        log.lock().unwrap().push(format!("{}:{pos}", t.status));
    })
}

#[tokio::test]
async fn queued_task_and_on_update() {
    let queued = fixture_body("task_queued");
    let done = fixture_body("task_succeeded");
    let states = [
        with(&queued, json!({"queue_position": 3})),
        with(&queued, json!({"queue_position": 2})),
        queued.clone(),
        with(
            &queued,
            json!({"status": "processing", "queue_position": null, "started_at": queued["created_at"]}),
        ),
        done,
    ];
    let s = Server::start(move |_, i| Reply::json(200, &states[i.min(states.len() - 1)])).await;
    let (seen, log) = seen_log();
    let fast = || {
        WaitOptions::new()
            .poll_interval(Duration::from_millis(5))
            .max_poll_interval(Duration::from_millis(5))
    };
    let task = s
        .client()
        .build()
        .unwrap()
        .tasks()
        .wait("task_x", fast().on_update(log))
        .await
        .unwrap();
    assert_eq!(task.status, TaskStatus::Succeeded);
    assert_eq!(
        seen.lock().unwrap().join(" "),
        "queued:3 queued:2 queued:1 processing:- succeeded:-"
    );

    let first = queued.clone();
    let q = Server::start(move |_, _| Reply::json(200, &first)).await;
    let got = q
        .client()
        .build()
        .unwrap()
        .tasks()
        .get("task_x")
        .await
        .unwrap();
    assert_eq!(
        (got.status.clone(), got.queue_position),
        (TaskStatus::Queued, Some(1))
    );
    assert!(got.queued_at.is_some() && got.started_at.is_none());
    assert!(got.status.is_cancellable() && !TaskStatus::Succeeded.is_cancellable());

    // run: a task that never left the queue fails with queue_timeout and is not charged.
    let timed_out = with(
        &queued,
        json!({"status": "failed", "queue_position": null, "cost": "0.0000", "error": {"type": "rate_limit_error", "code": "queue_timeout",
            "message": "The task waited in the queue longer than the maximum queue time and was not started. Nothing was charged."}}),
    );
    let first = queued.clone();
    let r =
        Server::start(move |_, i| Reply::json(200, if i == 0 { &first } else { &timed_out })).await;
    let statuses = Arc::new(Mutex::new(Vec::new()));
    let log = statuses.clone();
    let w = fast().on_update(move |t: &Task| log.lock().unwrap().push(t.status.to_string()));
    let err = r
        .client()
        .build()
        .unwrap()
        .tasks()
        .run(
            TaskCreateParams {
                model: "v".into(),
                ..Default::default()
            },
            w,
        )
        .await
        .unwrap_err();
    let vber::Error::TaskFailed(t) = &err else {
        panic!("{err}")
    };
    assert_eq!(t.error.as_ref().unwrap().code, "queue_timeout");
    assert_eq!(t.cost.as_deref(), Some("0.0000"));
    assert_eq!(statuses.lock().unwrap().join(" "), "queued failed");
}

#[tokio::test]
async fn wait_polls_and_run_fails() {
    let queued = fixture_body("task_create");
    let done = fixture_body("task_succeeded");
    let (q2, d2) = (queued.clone(), done.clone());
    let s = Server::start(move |_, i| Reply::json(200, if i < 2 { &q2 } else { &d2 })).await;
    let task = s
        .client()
        .build()
        .unwrap()
        .tasks()
        .wait(
            queued["id"].as_str().unwrap(),
            WaitOptions::new().poll_interval(Duration::from_millis(10)),
        )
        .await
        .unwrap();
    assert_eq!(task.status, TaskStatus::Succeeded);
    assert_eq!(s.count(), 3);
    // The quote stays beside the charge once the task is terminal; it is an estimate, not a cap.
    assert!(task.cost.is_some() && task.cost_estimate.is_some() && task.max_cost.is_none());

    let capped = with(&done, json!({"max_cost": "0.5000"}));
    let m = Server::start(move |_, _| Reply::json(200, &capped)).await;
    assert_eq!(
        m.client()
            .build()
            .unwrap()
            .tasks()
            .get("task_1")
            .await
            .unwrap()
            .max_cost
            .as_deref(),
        Some("0.5000")
    );

    let failed = with(
        &done,
        json!({"status": "failed", "output": null, "cost": "0.0000", "error": {"type": "api_error", "code": "generation_failed", "message": "Generation failed."}}),
    );
    let f = Server::start(move |_, _| Reply::json(200, &failed)).await;
    let err = f
        .client()
        .build()
        .unwrap()
        .tasks()
        .run(
            TaskCreateParams {
                model: "v".into(),
                ..Default::default()
            },
            WaitOptions::new(),
        )
        .await
        .unwrap_err();
    let t = err.task().expect("the failed task");
    assert!(matches!(err, vber::Error::TaskFailed(_)));
    assert_eq!(
        (t.error.as_ref().unwrap().code.as_str(), t.cost.as_deref()),
        ("generation_failed", Some("0.0000"))
    );
    assert!(f.call(0).header("prefer").starts_with("wait="));
    // Prefer: wait rounds like the other SDKs, and no limit (Duration::MAX) never panics.
    let quick = WaitOptions::new().max_wait(Duration::from_millis(1600));
    let _ = f
        .client()
        .build()
        .unwrap()
        .tasks()
        .run(
            TaskCreateParams {
                model: "v".into(),
                ..Default::default()
            },
            quick,
        )
        .await;
    assert_eq!(f.call(1).header("prefer"), "wait=2");
    let forever = WaitOptions::new().max_wait(Duration::MAX);
    let err = f
        .client()
        .build()
        .unwrap()
        .tasks()
        .run(
            TaskCreateParams {
                model: "v".into(),
                ..Default::default()
            },
            forever,
        )
        .await
        .unwrap_err();
    assert!(matches!(err, vber::Error::TaskFailed(_)));
    assert_eq!(f.call(2).header("prefer"), "wait=60");

    let waiting = fixture_body("task_queued");
    let id = waiting["id"].as_str().unwrap().to_string();
    let q = Server::start(move |_, _| Reply::json(200, &waiting)).await;
    let w = WaitOptions::new()
        .max_wait(Duration::from_millis(60))
        .poll_interval(Duration::from_millis(20));
    let err = q
        .client()
        .build()
        .unwrap()
        .tasks()
        .wait("task_x", w)
        .await
        .unwrap_err();
    assert!(matches!(&err, vber::Error::WaitTimeout(t) if t.id == id));
    assert!(
        err.to_string().contains("still queued (position 1)"),
        "{err}"
    );
}

#[tokio::test]
async fn downloads_never_send_the_key() {
    let cdn = Server::start(|_, _| {
        Reply {
            status: 200,
            body: b"\x00\x00\x00\x18ftypmp42".to_vec(),
            ..Reply::default()
        }
        .header("Content-Type", "video/mp4")
    })
    .await;
    let target = format!("{}/r/out.mp4", cdn.url);
    let api = Server::start(move |_, _| Reply::status(302).header("Location", &target)).await;
    let c = api.client().header("X-Secret", "s").build().unwrap();
    let mut task = Task::new("task_1", TaskStatus::Succeeded);
    task.output = Some(obj(
        json!({"thumbnail_url": format!("{}/t.jpg", cdn.url), "video_url": format!("{}/v.mp4", cdn.url)}),
    ));
    let urls = task.output_urls();
    assert_eq!(urls.len(), 2);
    assert!(urls[0].ends_with("/v.mp4"), "{urls:?}");
    let path = std::env::temp_dir().join(format!("vber-sdk-test-{}.mp4", std::process::id()));
    assert_eq!(c.tasks().download_to(&task, &path).await.unwrap(), 12);
    assert_eq!(&std::fs::read(&path).unwrap()[4..8], b"ftyp");
    let _ = std::fs::remove_file(&path);
    assert_eq!(cdn.call(0).header("authorization"), "");
    assert_eq!(cdn.call(0).header("x-secret"), "");

    let v = c
        .videos()
        .download_content("task_1", Some("thumbnail"))
        .await
        .unwrap();
    assert_eq!(v.bytes().await.unwrap().len(), 12);
    assert_eq!(api.call(0).query("variant"), Some("thumbnail"));
    assert_ne!(api.call(0).header("authorization"), "");
    assert_eq!(cdn.call(1).header("authorization"), "");
    assert_eq!(cdn.call(1).path, "/r/out.mp4");
    assert!(
        c.tasks()
            .download(&Task::new("t", TaskStatus::Failed), 0)
            .await
            .is_err(),
        "a failed task has no results"
    );
}

#[tokio::test]
async fn videos_create_list_delete() {
    let s = Server::start(|r, _| match r.method.as_str() {
        "DELETE" => Reply::json(
            200,
            &json!({"id": "task_1", "object": "video.deleted", "deleted": true}),
        ),
        "GET" => Reply::fixture("video_list"),
        _ => Reply::fixture("video_create"),
    })
    .await;
    let c = s.client().build().unwrap();
    let p = VideoCreateParams {
        model: "m".into(),
        prompt: Some("fox".into()),
        seconds: Some("4".into()),
        ..Default::default()
    };
    let v = c
        .videos()
        .with_options(RequestOptions::new().wait(Duration::from_secs(10)))
        .create(p)
        .await
        .unwrap();
    assert_eq!(v.object, "video");
    assert_eq!(s.call(0).header("prefer"), "wait=10");
    let page = c
        .videos()
        .list(&VideoListParams {
            limit: Some(1),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(page.data[0].object, "video");
    assert!(c.videos().delete("task_1").await.unwrap().deleted);
    let file = FileData::new("ref.png", "image/png", &b"png"[..]);
    let _ = c
        .videos()
        .create(VideoCreateParams {
            model: "m".into(),
            prompt: Some("p".into()),
            input_reference_file: Some(file),
            ..Default::default()
        })
        .await;
    assert!(
        s.call(3)
            .body_text()
            .contains("name=\"input_reference\"; filename=\"ref.png\"")
    );
}

#[tokio::test]
async fn files_upload() {
    let storage = Server::start(|_, _| Reply::status(200)).await;
    let mut created = fixture_body("file_create");
    created["upload"]["url"] = Value::String(format!(
        "{}/up/x.png?X-Amz-Credential=EXAMPLEKEY%2F20261214%2Fus-east-1&X-Amz-Signature=abc",
        storage.url
    ));
    let api = Server::start(move |r, i| {
        if r.method == "POST" {
            return Reply::json(200, &created);
        }
        let mut ready = created.clone();
        ready.as_object_mut().unwrap().remove("upload");
        if i < 2 {
            ready["status"] = json!("pending");
        } else {
            ready["status"] = json!("ready");
            ready["url"] = json!("http://api.test/v1/files/x");
        }
        Reply::json(200, &ready)
    })
    .await;
    let f = api
        .client()
        .build()
        .unwrap()
        .files()
        .upload("fox.png", "image/png", &b"hello png"[..])
        .await
        .unwrap();
    assert_eq!(f.status, "ready");
    let reg = api.call(0).json();
    assert_eq!(reg["size"], json!(9));
    assert_eq!(reg["sha256"].as_str().unwrap().len(), 64);
    let put = storage.call(0);
    assert_eq!(put.method, "PUT");
    assert_eq!(put.header("authorization"), "");
    assert_eq!(put.body, b"hello png");
    assert_eq!(put.header("content-type"), "image/png");
    assert_eq!(
        put.query("X-Amz-Credential"),
        Some("EXAMPLEKEY/20261214/us-east-1")
    );
}

#[tokio::test]
async fn chat_tool_round_trip() {
    let s = Server::start(|_, i| {
        let mut body = fixture_body("chat_completion");
        if i == 0 {
            body["choices"][0]["finish_reason"] = json!("tool_calls");
            body["choices"][0]["message"] = json!({
                "role": "assistant",
                "content": null,
                "tool_calls": [{
                    "id": "call_1",
                    "type": "function",
                    "function": {"name": "get_weather", "arguments": "{\"city\":\"Oslo\"}"}
                }]
            });
        }
        Reply::json(200, &body)
    })
    .await;
    let c = s.client().build().unwrap();
    let tools = vec![json!({
        "type": "function",
        "function": {
            "name": "get_weather",
            "parameters": {"type": "object", "properties": {"city": {"type": "string"}}, "required": ["city"]}
        }
    })];
    let mut messages = vec![ChatMessage::user("Weather in Oslo?")];
    let first = c
        .chat()
        .completions()
        .create(ChatCompletionParams {
            model: "m".into(),
            messages: messages.clone(),
            tools: tools.clone(),
            ..Default::default()
        })
        .await
        .unwrap();
    assert_eq!(s.call(0).json()["tools"], json!(tools));
    let reply = first.choices[0].message.clone();
    assert_eq!(reply.tool_calls[0].function.name, "get_weather");
    let call_id = reply.tool_calls[0].id.clone();
    messages.push(reply.into());
    messages.push(ChatMessage::tool(call_id, "{\"temp_c\":-3}"));
    c.chat()
        .completions()
        .create(ChatCompletionParams {
            model: "m".into(),
            messages,
            tools,
            ..Default::default()
        })
        .await
        .unwrap();
    let sent = s.call(1).json();
    assert_eq!(
        sent["messages"][1],
        json!({
            "role": "assistant",
            "content": null,
            "tool_calls": [{
                "id": "call_1",
                "type": "function",
                "function": {"name": "get_weather", "arguments": "{\"city\":\"Oslo\"}"}
            }]
        })
    );
    assert_eq!(
        sent["messages"][2],
        json!({"role": "tool", "content": "{\"temp_c\":-3}", "tool_call_id": "call_1"})
    );
}

#[test]
fn chat_message_from_completion_message() {
    let mut m = ChatCompletionMessage::default();
    m.content = Some("Hi".into());
    m.reasoning_content = Some("thinking".into());
    let sent = ChatMessage::from(m);
    assert_eq!(sent.role, "assistant", "an empty role is the assistant's");
    assert_eq!(sent.content, Some(json!("Hi")));
    assert!(sent.tool_calls.is_empty());
    assert_eq!(
        serde_json::to_value(&sent).unwrap(),
        json!({"role": "assistant", "content": "Hi"})
    );
}

#[tokio::test]
async fn download_errors_keep_the_storage_body_out() {
    let xml = "<?xml version=\"1.0\"?><Error><Code>AccessDenied</Code><BucketName>private-results</BucketName><Key>acct/task_1/out.mp4</Key></Error>";
    let cdn = Server::start(move |r, _| {
        let status = if r.path.starts_with("/gone") {
            404
        } else {
            403
        };
        Reply {
            status,
            body: xml.as_bytes().to_vec(),
            ..Reply::default()
        }
        .header("Content-Type", "application/xml")
    })
    .await;
    let target = format!("{}/denied/out.mp4", cdn.url);
    let api = Server::start(move |_, _| Reply::status(302).header("Location", &target)).await;
    let c = api.client().build().unwrap();

    let err = c
        .videos()
        .download_content("task_1", None)
        .await
        .unwrap_err();
    let e = err.api().expect("an API error");
    assert!(e.is(ErrorKind::PermissionDenied), "{e:?}");
    assert_eq!(e.status, 403);
    assert_eq!(
        e.message,
        format!(
            "could not download the file: HTTP 403 from {}",
            cdn.url.trim_start_matches("http://")
        )
    );
    assert!(e.body.is_empty());
    assert!(!err.to_string().contains("private-results"), "{err}");

    let mut task = Task::new("task_1", TaskStatus::Succeeded);
    task.output = Some(obj(json!({"video_url": format!("{}/gone.mp4", cdn.url)})));
    let err = c.tasks().download(&task, 0).await.unwrap_err();
    assert!(err.is(ErrorKind::NotFound), "{err:?}");
    assert_eq!(
        err.api().unwrap().message,
        format!(
            "could not download the file: HTTP 404 from {}",
            cdn.url.trim_start_matches("http://")
        )
    );
}

#[tokio::test]
async fn upload_errors_keep_the_storage_body_out() {
    let xml =
        "<Error><Code>SignatureDoesNotMatch</Code><Key>uploads/quarantine/x.png</Key></Error>";
    let storage = Server::start(move |_, _| Reply {
        status: 403,
        body: xml.as_bytes().to_vec(),
        ..Reply::default()
    })
    .await;
    let mut created = fixture_body("file_create");
    created["upload"]["url"] = Value::String(format!("{}/up/x.png", storage.url));
    let api = Server::start(move |_, _| Reply::json(200, &created)).await;
    let err = api
        .client()
        .build()
        .unwrap()
        .files()
        .upload("fox.png", "image/png", &b"hello png"[..])
        .await
        .unwrap_err();
    assert!(err.is(ErrorKind::PermissionDenied), "{err:?}");
    assert_eq!(
        err.api().unwrap().message,
        format!(
            "could not upload the file: HTTP 403 to {}",
            storage.url.trim_start_matches("http://")
        )
    );
    assert!(!err.to_string().contains("quarantine"), "{err}");
}
