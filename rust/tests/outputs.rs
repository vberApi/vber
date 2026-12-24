//! Results of several files: what each file is, the names they are saved under, and saving them all.
mod common;

use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};

use common::*;
use serde_json::{Value, json};
use vber::*;

const OBJ_NAMES: [&str; 5] = [
    "model.obj",
    "model.mtl",
    "model_base_color.png",
    "model_normal.png",
    "part-1.zip",
];

fn cases() -> Vec<Value> {
    fixture("output_files")["cases"].as_array().unwrap().clone()
}

fn task(output: &Value) -> Task {
    let mut t = Task::new("task_1", TaskStatus::Succeeded);
    t.output = output.as_object().cloned();
    t
}

/// The output of the OBJ set, its files served under `base` with `query` on their links.
fn obj_set(base: &str, query: &str) -> Value {
    let mut out = cases()
        .into_iter()
        .find(|c| c["name"].as_str().unwrap().starts_with("an OBJ"))
        .unwrap()["output"]
        .take();
    let link = |v: &Value| {
        let url = v.as_str().unwrap().replace("https://cdn.vber.ai", base);
        json!(format!("{url}{query}"))
    };
    out["model_url"] = link(&out["model_url"]);
    for e in out["outputs"].as_array_mut().unwrap() {
        e["url"] = link(&e["url"]);
    }
    out
}

struct Dir(PathBuf);

impl Dir {
    fn new(name: &str) -> Dir {
        let dir = std::env::temp_dir().join(format!("vber-outputs-{name}-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        Dir(dir)
    }
}

impl Drop for Dir {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

fn names(dir: &Path) -> Vec<String> {
    let mut out: Vec<String> = std::fs::read_dir(dir)
        .unwrap()
        .map(|e| e.unwrap().file_name().into_string().unwrap())
        .collect();
    out.sort();
    out
}

fn ok(body: &str) -> Reply {
    Reply {
        body: body.into(),
        ..Reply::status(200)
    }
}

#[test]
fn every_file_once_with_a_safe_name() {
    for case in cases() {
        let t = task(&case["output"]);
        let files = t.output_files();
        assert_eq!(
            serde_json::to_value(&files).unwrap(),
            case["files"],
            "{}",
            case["name"]
        );
        let urls: Vec<&str> = files.iter().map(|f| f.url.as_str()).collect();
        assert_eq!(t.output_urls(), urls);
        let mut seen: Vec<String> = files.iter().map(|f| f.filename.to_lowercase()).collect();
        assert!(
            seen.iter()
                .all(|n| !n.contains(['/', '\\']) && !n.starts_with('.'))
        );
        seen.sort();
        seen.dedup();
        assert_eq!(seen.len(), files.len(), "{}", case["name"]);
    }
}

#[test]
fn a_webhook_event_carries_the_same_files() {
    let set = task(&obj_set("https://c", ""));
    let body = json!({"id": "evt_1", "object": "event", "type": "task.succeeded", "created_at": 1, "data": set}).to_string();
    let now = std::time::UNIX_EPOCH.elapsed().unwrap().as_secs() as i64;
    let sig = sign_webhook(body.as_bytes(), "whsec_x", now);
    let event = verify_webhook(
        body.as_bytes(),
        &sig,
        &["whsec_x"],
        VerifyOptions::default(),
    );
    let got = event.unwrap().task().unwrap().output_files();
    assert_eq!(got, set.output_files());
    assert_eq!(got[1].filename, "model.mtl");
}

#[tokio::test]
async fn a_set_keeps_its_names_and_what_is_there_is_skipped() {
    let cdn = Server::start(|r, _| ok(&r.path)).await;
    let c = cdn.client().header("X-Secret", "s").build().unwrap();
    let (t, dir) = (task(&obj_set(&cdn.url, "")), Dir::new("set"));
    let saved = c.tasks().download_all(&t, &dir.0).await.unwrap();
    let folder = dir.0.join("task_1");
    let paths: Vec<PathBuf> = saved.iter().map(|s| s.path.clone()).collect();
    assert_eq!(paths, OBJ_NAMES.map(|n| folder.join(n)));
    let mtl = std::fs::read_to_string(folder.join("model.mtl")).unwrap();
    assert_eq!(mtl, "/r7d/d2/model.mtl");
    assert_eq!(saved[1].bytes, mtl.len() as u64);
    for i in 0..5 {
        assert_eq!(cdn.call(i).header("authorization"), "");
        assert_eq!(cdn.call(i).header("x-secret"), "");
    }
    let again = c.tasks().download_all(&t, &dir.0).await.unwrap();
    assert!(again.iter().all(|s| s.skipped));
    assert_eq!(cdn.count(), 5);
}

#[tokio::test]
async fn a_set_opens_from_its_folder() {
    let sets: Vec<Value> = cases()
        .into_iter()
        .filter(|c| c["references"].is_array())
        .collect();
    assert_eq!(sets.len(), 2);
    for (i, case) in sets.into_iter().enumerate() {
        let bodies = case["bodies"].clone();
        let cdn = Server::start(move |r, _| {
            // The server sees the path decoded: the folder says which file it is.
            let folder = r.path.rsplit_once('/').unwrap().0;
            let mut files = bodies.as_object().unwrap().iter();
            let (_, body) = files.find(|(link, _)| link.contains(folder)).unwrap();
            ok(body.as_str().unwrap()).header("Content-Type", "image/jpeg")
        })
        .await;
        let output = case["output"].to_string();
        let output = output.replace("https://cdn.vber.ai", &cdn.url);
        let t = task(&serde_json::from_str(&output).unwrap());
        let dir = Dir::new(&format!("opens-{i}"));
        let c = cdn.client().build().unwrap();
        let saved = c.tasks().download_all(&t, &dir.0).await.unwrap();
        assert!(saved.iter().all(|s| Some(s.bytes) == s.file.size));
        for r in case["references"].as_array().unwrap() {
            let at = |k: &str| dir.0.join("task_1").join(r[k].as_str().unwrap());
            let body = std::fs::read_to_string(at("in")).unwrap();
            assert!(body.contains(r["says"].as_str().unwrap()), "{r}");
            assert!(at("finds").is_file(), "{r}");
        }
    }
}

#[tokio::test]
async fn one_failed_file_leaves_the_others_and_the_next_call_fetches_only_it() {
    let broken = Arc::new(AtomicBool::new(true));
    let on = broken.clone();
    let s = Server::start(move |r, _| {
        if r.path.starts_with("/v1/tasks/") {
            // The task has no new links.
            return Reply::json(200, &json!({"id": "task_1", "status": "succeeded"}));
        }
        let bad = r.path.ends_with("model.mtl") || r.path.ends_with("normal.png");
        if on.load(Ordering::SeqCst) && bad {
            return Reply::status(404);
        }
        ok("x")
    })
    .await;
    let c = s.client().build().unwrap();
    let (t, dir) = (task(&obj_set(&s.url, "")), Dir::new("partial"));
    let err = c.tasks().download_all(&t, &dir.0).await.unwrap_err();
    assert_eq!(err.task_id(), Some("task_1"));
    assert!(err.to_string().contains("2 of 5 files"), "{err}");
    let Error::Download(e) = err else {
        panic!("{err}")
    };
    let failed: Vec<&str> = e.failed.iter().map(|(f, _)| f.filename.as_str()).collect();
    assert_eq!(failed, ["model.mtl", "model_normal.png"]);
    assert!(e.failed[0].1.is(ErrorKind::NotFound));
    assert_eq!((e.saved.len(), s.count()), (3, 6), "one read of the task");
    broken.store(false, Ordering::SeqCst);
    let saved = c.tasks().download_all(&t, &dir.0).await.unwrap();
    let skipped: Vec<bool> = saved.iter().map(|s| s.skipped).collect();
    assert_eq!(skipped, [true, false, true, false, true]);
    assert_eq!(s.count(), 8);
}

#[tokio::test]
async fn an_expired_link_is_renewed() {
    let cdn = Server::start(|r, _| match r.query("sig") {
        Some("new") => ok("x"),
        _ => Reply::status(403),
    })
    .await;
    let fresh =
        json!({"id": "task_1", "status": "succeeded", "output": obj_set(&cdn.url, "?sig=new")});
    let api = Server::start(move |_, _| Reply::json(200, &fresh)).await;
    let c = api.client().build().unwrap();
    let dir = Dir::new("renewed");
    let old = task(&obj_set(&cdn.url, "?sig=old"));
    let saved = c.tasks().download_all(&old, &dir.0).await.unwrap();
    assert_eq!(saved.len(), 5);
    assert!(saved.iter().all(|s| s.file.url.ends_with("sig=new")));
    assert_eq!((api.count(), cdn.count()), (1, 1 + 5));
}

#[tokio::test]
async fn the_type_names_a_bare_file_and_a_cut_one_leaves_nothing() {
    let cdn = Server::start(|r, _| {
        let reply = ok("glTF").header("Content-Type", "model/gltf-binary; x=1");
        if r.path.ends_with(".obj") {
            return reply.header("Content-Length", "9");
        }
        reply
    })
    .await;
    let c = cdn.client().build().unwrap();
    let dir = Dir::new("typed");
    let mut bare = task(&json!({"model_url": format!("{}/a/output", cdn.url)}));
    bare.id = "task_2".into();
    let saved = c.tasks().download_all(&bare, &dir.0).await.unwrap();
    assert!(saved[0].path.ends_with("task_2/model.glb"));
    assert!(c.tasks().download_all(&bare, &dir.0).await.unwrap()[0].skipped);

    let set = task(&obj_set(&cdn.url, ""));
    let err = c.tasks().download_all(&set, &dir.0).await.unwrap_err();
    assert!(
        matches!(&err, Error::Download(e) if e.failed.len() == 1 && e.failed[0].1.is_connection()),
        "{err}"
    );
    assert_eq!(names(&dir.0.join("task_1")), OBJ_NAMES[1..]);
}

#[tokio::test]
async fn nothing_to_download_is_said() {
    let s = Server::start(|_, _| Reply::status(500)).await;
    let c = s.client().build().unwrap();
    let dir = Dir::new("nothing");
    let mut expired = Task::new("t", TaskStatus::Succeeded);
    expired.output_expired = true;
    let mut failed = Task::new("t", TaskStatus::Failed);
    failed.output = task(&obj_set(&s.url, "")).output;
    let mut outside = task(&obj_set(&s.url, ""));
    outside.id = "../../up".into();
    for (t, want) in [
        (expired, "they have expired"),
        (task(&json!({"text": "{}"})), "no result files"),
        (failed, "only succeeded"),
        (outside, "not a task id"),
    ] {
        let err = c.tasks().download_all(&t, &dir.0).await.unwrap_err();
        assert!(err.to_string().contains(want), "{err}");
    }
    assert!(!dir.0.exists() && s.count() == 0);
}
