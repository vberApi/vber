//! Waits that outlive failed polls, bodies cut off or stalled, and downloads cut off.

use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use tokio::io::{AsyncReadExt, AsyncWriteExt};
use tokio::net::TcpListener;

use crate::{
    ChatCompletionParams, Client, ClientBuilder, Error, ErrorKind, Task, TaskCreateParams,
    TaskStatus, WaitOptions,
};

/// What the stub answers.
#[derive(Clone)]
enum Step {
    Answer(u16, String),
    RetryAfter(&'static str),
    /// Closes the connection without an answer.
    Reset,
    /// Sends half of the body, then closes the connection.
    Cut(u16, String),
    /// Sends half of the body, then nothing.
    Stall(u16, String),
    Slow(Duration, String),
}

use Step::*;

struct Stub {
    url: String,
    /// The head of every request.
    heads: Arc<Mutex<Vec<String>>>,
}

impl Stub {
    /// Answers request `i` with step `i`, the last one from then on.
    async fn start(steps: Vec<Step>) -> Stub {
        let listener = TcpListener::bind("127.0.0.1:0").await.unwrap();
        let url = format!("http://{}", listener.local_addr().unwrap());
        let heads: Arc<Mutex<Vec<String>>> = Arc::default();
        let seen = heads.clone();
        tokio::spawn(async move {
            while let Ok((mut sock, _)) = listener.accept().await {
                let (seen, steps) = (seen.clone(), steps.clone());
                tokio::spawn(async move {
                    let mut buf = Vec::new();
                    let head = loop {
                        let mut chunk = [0u8; 4096];
                        let n = sock.read(&mut chunk).await.unwrap_or(0);
                        if n == 0 {
                            return;
                        }
                        buf.extend_from_slice(&chunk[..n]);
                        let text = String::from_utf8_lossy(&buf).to_ascii_lowercase();
                        if let Some((head, body)) = text.split_once("\r\n\r\n") {
                            let len = field(head, "content-length").parse().unwrap_or(0);
                            if body.len() >= len {
                                break head.to_string();
                            }
                        }
                    };
                    let step = {
                        let mut seen = seen.lock().unwrap();
                        seen.push(head);
                        steps[(seen.len() - 1).min(steps.len() - 1)].clone()
                    };
                    let (status, body, extra) = match &step {
                        Answer(status, body) | Cut(status, body) | Stall(status, body) => {
                            (*status, body.clone(), String::new())
                        }
                        RetryAfter(s) => (503, "{}".into(), format!("Retry-After: {s}\r\n")),
                        Slow(d, body) => {
                            tokio::time::sleep(*d).await;
                            (200, body.clone(), String::new())
                        }
                        Reset => return,
                    };
                    let sent = match &step {
                        Cut(..) | Stall(..) => &body[..body.len() / 2],
                        _ => &body[..],
                    };
                    let head = format!(
                        "HTTP/1.1 {status} X\r\nContent-Length: {}\r\n{extra}Connection: close\r\n\r\n",
                        body.len()
                    );
                    let _ = sock.write_all(head.as_bytes()).await;
                    let _ = sock.write_all(sent.as_bytes()).await;
                    let _ = sock.flush().await;
                    if matches!(step, Stall(..)) {
                        tokio::time::sleep(Duration::from_secs(30)).await;
                    }
                });
            }
        });
        Stub { url, heads }
    }

    fn client(&self, set: impl FnOnce(ClientBuilder) -> ClientBuilder) -> Client {
        let builder = Client::builder()
            .api_key("sk-vb-x")
            .base_url(&self.url)
            .max_retries(0);
        set(builder).build().unwrap()
    }

    fn count(&self) -> usize {
        self.heads.lock().unwrap().len()
    }

    fn header(&self, i: usize, name: &str) -> String {
        field(&self.heads.lock().unwrap()[i], name).to_string()
    }
}

fn field<'a>(head: &'a str, name: &str) -> &'a str {
    head.lines()
        .find_map(|l| l.strip_prefix(name)?.strip_prefix(": "))
        .unwrap_or("")
}

fn running() -> String {
    r#"{"id":"task_1","status":"processing"}"#.into()
}

fn done() -> String {
    r#"{"id":"task_1","status":"succeeded"}"#.into()
}

fn refusal(code: &str) -> String {
    format!(r#"{{"error":{{"type":"t","code":"{code}","message":"m","details":{{"limit":0}}}}}}"#)
}

fn quick() -> WaitOptions<'static> {
    let ms = Duration::from_millis(1);
    WaitOptions::new().poll_interval(ms).max_poll_interval(ms)
}

fn params() -> TaskCreateParams {
    TaskCreateParams {
        model: "m".into(),
        ..Default::default()
    }
}

fn short(b: ClientBuilder) -> ClientBuilder {
    b.timeout(Duration::from_millis(200))
}

fn with_grace(mut client: Client, d: Duration) -> Client {
    assert_eq!(client.inner.poll_grace, Duration::from_secs(300));
    Arc::get_mut(&mut client.inner).unwrap().poll_grace = d;
    client
}

#[tokio::test]
async fn a_wait_survives_transient_polls() {
    let polls = vec![
        Answer(500, refusal("internal_error")),
        Answer(502, String::new()),
        Answer(408, String::new()),
        Answer(429, refusal("rate_limit_exceeded")),
        Reset,
        Cut(200, running()),
        Stall(200, running()),
        Answer(200, done()),
    ];
    let n = polls.len();
    let wait = Stub::start(polls.clone()).await;
    let task = wait.client(short).tasks().wait("task_1", quick()).await;
    assert_eq!(task.unwrap().status, TaskStatus::Succeeded);
    assert_eq!(wait.count(), n);

    let mut steps = vec![Answer(200, running())];
    steps.extend(polls);
    let run = Stub::start(steps).await;
    let task = run.client(short).tasks().run(params(), quick()).await;
    assert_eq!(task.unwrap().status, TaskStatus::Succeeded);
    assert_eq!(run.count(), n + 1);
}

#[tokio::test]
async fn a_wait_honours_retry_after() {
    let s = Stub::start(vec![RetryAfter("0.3"), Answer(200, done())]).await;
    let started = Instant::now();
    s.client(|b| b)
        .tasks()
        .wait("task_1", quick())
        .await
        .unwrap();
    assert!(started.elapsed() >= Duration::from_millis(300));
}

#[tokio::test]
async fn a_wait_ends_at_once_on_other_errors() {
    for (status, code, kind) in [
        (400, "invalid_parameter", ErrorKind::BadRequest),
        (401, "revoked_api_key", ErrorKind::Authentication),
        (403, "scope_not_allowed", ErrorKind::PermissionDenied),
        (404, "resource_not_found", ErrorKind::NotFound),
        (429, "concurrency_limit_exceeded", ErrorKind::RateLimit),
    ] {
        let s = Stub::start(vec![Answer(200, running()), Answer(status, refusal(code))]).await;
        let err = s
            .client(|b| b)
            .tasks()
            .run(params(), quick())
            .await
            .unwrap_err();
        assert!(err.is(kind), "{err}");
        assert_eq!(err.task_id(), Some("task_1"));
        assert!(err.to_string().contains("task_1"), "{err}");
        assert_eq!(s.count(), 2, "{err}");
    }
    let s = Stub::start(vec![Answer(200, running()), Answer(200, "<html>".into())]).await;
    let err = s
        .client(|b| b)
        .tasks()
        .run(params(), quick())
        .await
        .unwrap_err();
    assert!(matches!(err, Error::Decode { .. }), "{err}");
    assert_eq!(err.task_id(), Some("task_1"));
    assert!(err.to_string().contains("task_1"), "{err}");

    let s = Stub::start(vec![Answer(400, refusal("invalid_parameter"))]).await;
    let err = s
        .client(|b| b)
        .tasks()
        .run(params(), quick())
        .await
        .unwrap_err();
    assert_eq!(err.task_id(), None);
}

#[tokio::test]
async fn a_wait_gives_up_without_good_answers() {
    // The last poll gets a thirtieth of this: enough for the stub's answer on a busy machine.
    let grace = Duration::from_secs(3);
    let s = Stub::start(vec![
        Answer(200, running()),
        Answer(500, refusal("internal_error")),
    ])
    .await;
    let client = with_grace(s.client(|b| b), grace);
    let err = client.tasks().run(params(), quick()).await.unwrap_err();
    assert!(err.is(ErrorKind::Internal), "{err}");
    assert_eq!(err.task_id(), Some("task_1"));
    assert!(s.count() > 2);

    // A poll that stalls is cut there too, long before its attempt timeout.
    let s = Stub::start(vec![Stall(200, running())]).await;
    let client = with_grace(s.client(|b| b), Duration::from_millis(200));
    let err = client.tasks().wait("task_1", quick()).await.unwrap_err();
    assert!(err.is_timeout(), "{err}");
    assert_eq!(err.task_id(), Some("task_1"));
    assert!(err.to_string().contains("task_1"), "{err}");
}

#[tokio::test]
async fn max_wait_ends_a_wait_whose_polls_fail() {
    let s = Stub::start(vec![Answer(500, refusal("internal_error"))]).await;
    let w = quick().max_wait(Duration::from_millis(100));
    let err = s.client(|b| b).tasks().wait("task_1", w).await.unwrap_err();
    assert!(matches!(err, Error::WaitTimeout(_)), "{err}");
    assert_eq!(err.task_id(), Some("task_1"));
    assert!(err.to_string().contains("task_1"), "{err}");
}

#[tokio::test]
async fn cut_bodies_are_retried() {
    let refused = refusal("invalid_json");
    for (first, stalled) in [
        (Cut(200, running()), false),
        (Stall(200, running()), true),
        (Cut(400, refused.clone()), false),
        (Stall(400, refused), true),
    ] {
        let s = Stub::start(vec![first.clone(), Answer(200, running())]).await;
        let client = s.client(|b| short(b).max_retries(1));
        assert_eq!(client.tasks().create(params()).await.unwrap().id, "task_1");
        assert_eq!(s.count(), 2);
        assert!(s.header(0, "idempotency-key").starts_with("sdk-"));
        assert_eq!(
            s.header(0, "idempotency-key"),
            s.header(1, "idempotency-key")
        );

        let s = Stub::start(vec![first]).await;
        let err = s.client(short).tasks().create(params()).await.unwrap_err();
        assert!(err.is_connection(), "{err}");
        assert_eq!(err.is_timeout(), stalled, "{err}");
    }
}

#[tokio::test]
async fn streams_cut_off_or_refused() {
    let chat = ChatCompletionParams {
        model: "m".into(),
        ..Default::default()
    };
    let s = Stub::start(vec![Cut(200, "data: {}\n\n".repeat(6))]).await;
    let client = s.client(|b| b.max_retries(2));
    let mut stream = client
        .chat()
        .completions()
        .create_stream(chat.clone())
        .await
        .unwrap();
    let err = loop {
        match stream.next().await.expect("an error before the end") {
            Ok(_) => {}
            Err(e) => break e,
        }
    };
    assert!(err.is_connection(), "{err}");
    assert_eq!(s.count(), 1);

    // The attempt timeout bounds the error body of a refused stream, not the time before it.
    let s = Stub::start(vec![Stall(400, refusal("invalid_json"))]).await;
    let client = s.client(short);
    let err = client
        .chat()
        .completions()
        .create_stream(chat)
        .await
        .unwrap_err();
    assert!(err.is_timeout(), "{err}");
}

#[tokio::test]
async fn a_cut_download_leaves_no_partial_file() {
    let file = || Cut(200, "the new content of the file".into());
    let s = Stub::start(vec![
        file(),
        file(),
        Stall(200, "the new content".into()),
        Answer(200, "new".into()),
    ])
    .await;
    let client = s.client(|b| b.max_retries(2));
    let mut task = Task::new("task_1", TaskStatus::Succeeded);
    let url = format!("{}/v.mp4", s.url);
    task.output = serde_json::json!({ "video_url": url }).as_object().cloned();

    let dir = std::env::temp_dir().join(crate::request::idempotency_key());
    std::fs::create_dir(&dir).unwrap();
    let names = || std::fs::read_dir(&dir).unwrap().count();
    let (old, fresh) = (dir.join("old.mp4"), dir.join("fresh.mp4"));
    std::fs::write(&old, "old").unwrap();

    let tasks = client.tasks();
    for path in [&old, &fresh] {
        let err = tasks.download_to(&task, path).await.unwrap_err();
        assert!(err.is_connection(), "{err}");
    }
    // Dropping the future cleans up as well.
    let dropped = tokio::time::timeout(Duration::from_millis(200), tasks.download_to(&task, &old));
    assert!(dropped.await.is_err());
    assert_eq!(std::fs::read_to_string(&old).unwrap(), "old");
    assert_eq!((names(), s.count()), (1, 3));

    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let mode = |p| std::fs::metadata(p).unwrap().permissions().mode() & 0o777;
        std::fs::set_permissions(&old, std::fs::Permissions::from_mode(0o640)).unwrap();
        let link = dir.join("link.mp4");
        std::os::unix::fs::symlink(&old, &link).unwrap();
        assert_eq!(tasks.download_to(&task, &link).await.unwrap(), 3);
        assert!(std::fs::symlink_metadata(&link).unwrap().is_symlink());
        assert_eq!(mode(&old), 0o640);
        std::fs::remove_file(&link).unwrap();
        assert_eq!(tasks.download_to(&task, "/dev/null").await.unwrap(), 3);
    }
    for path in [&old, &fresh] {
        assert_eq!(tasks.download_to(&task, path).await.unwrap(), 3);
        assert_eq!(std::fs::read_to_string(path).unwrap(), "new");
    }
    assert_eq!(names(), 2);
    std::fs::remove_dir_all(&dir).unwrap();
}

#[tokio::test]
async fn an_attempt_outlasts_prefer_wait() {
    let own = |b: ClientBuilder| {
        b.http_client(reqwest::Client::builder().timeout(Duration::from_millis(50)))
    };
    for set in [
        (|b: ClientBuilder| b.timeout(Duration::from_millis(50)))
            as fn(ClientBuilder) -> ClientBuilder,
        own,
    ] {
        let s = Stub::start(vec![Slow(Duration::from_millis(300), done())]).await;
        let task = s.client(set).tasks().run(params(), quick()).await;
        assert_eq!(task.unwrap().id, "task_1");
        assert_eq!(s.header(0, "prefer"), "wait=60");
    }
}

#[tokio::test]
async fn a_connection_error_names_only_the_host() {
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let addr = listener.local_addr().unwrap();
    drop(listener);
    let s = Stub::start(vec![Answer(200, done())]).await;
    let mut task = Task::new("task_1", TaskStatus::Succeeded);
    let signed = format!("http://{addr}/v.mp4?X-Amz-Signature=s3cr3t&X-Amz-Credential=AKIDEXAMPLE");
    task.output = serde_json::json!({ "video_url": signed })
        .as_object()
        .cloned();
    let err = s
        .client(|b| b)
        .tasks()
        .download(&task, 0)
        .await
        .unwrap_err();
    assert!(err.is_connection(), "{err}");
    let shown = format!("{err} {err:?}");
    for secret in ["s3cr3t", "AKIDEXAMPLE", "v.mp4", "?"] {
        assert!(!shown.contains(secret), "{shown}");
    }
    assert!(shown.contains(&addr.to_string()), "{shown}");
}

#[cfg(unix)]
#[tokio::test]
async fn a_locked_directory_gets_the_file_written_in_place() {
    use std::os::unix::fs::PermissionsExt;
    let s = Stub::start(vec![Answer(200, "new".into())]).await;
    let mut task = Task::new("task_1", TaskStatus::Succeeded);
    let url = format!("{}/v.mp4", s.url);
    task.output = serde_json::json!({ "video_url": url }).as_object().cloned();
    let dir = std::env::temp_dir().join(crate::request::idempotency_key());
    std::fs::create_dir(&dir).unwrap();
    let target = dir.join("v.mp4");
    std::fs::write(&target, "old content").unwrap();
    std::fs::set_permissions(&dir, std::fs::Permissions::from_mode(0o555)).unwrap();
    if std::fs::write(dir.join("probe"), "").is_ok() {
        // Root writes anywhere.
        std::fs::set_permissions(&dir, std::fs::Permissions::from_mode(0o755)).unwrap();
        std::fs::remove_dir_all(&dir).unwrap();
        return;
    }
    let client = s.client(|b| b);
    let tasks = client.tasks();
    let written = tasks.download_to(&task, &target).await;
    let fresh = tasks.download_to(&task, dir.join("fresh.mp4")).await;
    std::fs::set_permissions(&dir, std::fs::Permissions::from_mode(0o755)).unwrap();
    assert_eq!(written.unwrap(), 3);
    assert_eq!(std::fs::read_to_string(&target).unwrap(), "new");
    assert!(
        matches!(fresh, Err(Error::Io(ref e)) if e.kind() == std::io::ErrorKind::PermissionDenied),
        "{fresh:?}"
    );
    std::fs::remove_dir_all(&dir).unwrap();
}

#[tokio::test]
async fn a_request_still_running_is_waited_for_outside_the_retry_count() {
    let busy = Answer(409, refusal("request_in_progress"));
    // One retry, spent on the lost connection; the two conflicts do not count.
    let s = Stub::start(vec![
        Reset,
        busy.clone(),
        busy.clone(),
        Answer(200, running()),
    ])
    .await;
    let task = s
        .client(|b| b.max_retries(1))
        .tasks()
        .create(params())
        .await;
    assert_eq!(task.unwrap().id, "task_1");
    assert_eq!(s.count(), 4);
    let key = s.header(0, "idempotency-key");
    assert!(key.starts_with("sdk-"));
    for i in 1..4 {
        assert_eq!(s.header(i, "idempotency-key"), key);
    }

    // The wait ends (after 2 s here), and the error names the key; without retries, at once.
    for (retries, calls) in [(1, 3), (0, 1)] {
        let s = Stub::start(vec![busy.clone()]).await;
        let c = s.client(|b| b.max_retries(retries));
        let err = c.tasks().create(params()).await.unwrap_err();
        assert!(err.is(ErrorKind::Conflict), "{err}");
        assert_eq!(s.count(), calls);
        let key = s.header(0, "idempotency-key");
        assert_eq!(err.idempotency_key(), Some(key.as_str()));
        assert!(err.to_string().contains(&key), "{err}");
    }
}

#[tokio::test]
async fn a_lost_post_names_its_key() {
    let s = Stub::start(vec![Reset]).await;
    let c = s.client(|b| b);
    let err = c.tasks().create(params()).await.unwrap_err();
    let key = s.header(0, "idempotency-key");
    assert!(err.is_connection());
    assert_eq!(err.idempotency_key(), Some(key.as_str()));
    assert!(err.to_string().contains(&key), "{err}");
    // A GET has none.
    let err = c.tasks().get("task_1").await.unwrap_err();
    assert_eq!(err.idempotency_key(), None);
}

#[tokio::test]
async fn an_unreadable_answer_carries_its_key() {
    let chunk = concat!(
        r#"data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"hi"}}]}"#,
        "\n\n"
    );
    let failed = concat!(
        r#"data: {"error":{"type":"api_error","code":"generation_failed","message":"m"}}"#,
        "\n\n"
    );
    // Named in the message where the result is not known; an error event says how the request ended.
    for (step, named) in [
        (Answer(200, format!("{chunk}{failed}")), false),
        (Answer(200, format!("{chunk}data: oops\n\n")), true),
        (Answer(200, chunk.into()), true),
        (Cut(200, format!("{chunk}{chunk}")), true),
    ] {
        let s = Stub::start(vec![step]).await;
        let c = s.client(|b| b);
        let chat = ChatCompletionParams {
            model: "m".into(),
            ..Default::default()
        };
        let stream = c.chat().completions().create_stream(chat).await.unwrap();
        let err = stream.final_completion().await.unwrap_err();
        let key = s.header(0, "idempotency-key");
        assert_eq!(err.idempotency_key(), Some(key.as_str()), "{err}");
        assert_eq!(err.to_string().contains(&key), named, "{err}");
    }
    let s = Stub::start(vec![Answer(200, "<html>".into())]).await;
    let c = s.client(|b| b);
    let err = c.tasks().create(params()).await.unwrap_err();
    let key = s.header(0, "idempotency-key");
    assert_eq!(err.idempotency_key(), Some(key.as_str()));
    assert!(err.to_string().contains(&key), "{err}");
}
