//! The result files of a task: what each one is, the name to save it under, and saving them all.

use std::collections::{HashMap, HashSet};
use std::fmt;
use std::path::{Path, PathBuf};

use serde::Serialize;
use serde_json::Value;

use crate::error::{Error, Result};
use crate::resources::Tasks;
use crate::types::{Object, Task, TaskStatus};

/// One result file of a task ([`Task::output_files`]).
#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize)]
#[non_exhaustive]
pub struct OutputFile {
    /// Where to download it.
    pub url: String,
    /// `image`, `video`, `audio` or `3d`; `None` when nothing says.
    pub r#type: Option<String>,
    /// What the file is beside the result (`texture`, `material`, `layer`, `preview` …); `None` for
    /// the result itself. New roles can appear.
    pub role: Option<String>,
    /// The file extension without the dot (`glb`, `png` …); `None` when nothing says.
    pub format: Option<String>,
    /// Which one: of a texture `base_color`, of an animation its name.
    pub name: Option<String>,
    /// Its place among files of its kind, from 0.
    pub index: Option<u64>,
    /// The MIME type of its bytes. It can differ from the extension: a texture keeps the name its
    /// model refers to, whatever kind of image it holds.
    pub content_type: Option<String>,
    /// Its size in bytes.
    pub size: Option<u64>,
    /// The name to save it under, unique within the task and safe on every system. Files that refer
    /// to each other by name (an OBJ, its MTL, the textures) keep the names the API gives them.
    pub filename: String,
}

/// A result file on disk ([`Tasks::download_all`]).
#[derive(Debug, Clone, PartialEq, Eq)]
#[non_exhaustive]
pub struct SavedFile {
    /// The result file.
    pub file: OutputFile,
    /// Where it is.
    pub path: PathBuf,
    /// Its size.
    pub bytes: u64,
    /// It was there already, complete, from an earlier call: nothing was downloaded.
    pub skipped: bool,
}

/// The files [`Tasks::download_all`] could not save ([`Error::Download`]). The others are complete on
/// disk: call it again to fetch only what is missing.
#[derive(Debug)]
#[non_exhaustive]
pub struct DownloadError {
    /// The task.
    pub task_id: String,
    /// The files that are on disk.
    pub saved: Vec<SavedFile>,
    /// Each missing file with its error.
    pub failed: Vec<(OutputFile, Error)>,
}

impl fmt::Display for DownloadError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        let failed = self.failed.len();
        let mut shown: Vec<String> = self.failed[..failed.min(3)]
            .iter()
            .map(|(file, e)| format!("{}: {e}", file.filename))
            .collect();
        if failed > 3 {
            shown.push(format!("and {} more", failed - 3));
        }
        write!(
            f,
            "vber: {failed} of {} files of task {} were not saved ({}); call again to fetch only what is missing",
            failed + self.saved.len(),
            self.task_id,
            shown.join("; ")
        )
    }
}

const MAIN: [&str; 4] = ["model_url", "model_urls", "video_url", "video_urls"];
const STILLS: [&str; 4] = ["thumbnail", "last_frame", "preview", "cover"];
const KINDS: [(&str, &[&str]); 4] = [
    (
        "image",
        &["thumbnail", "frame", "preview", "cover", "image"],
    ),
    ("video", &["video"]),
    ("audio", &["audio"]),
    ("3d", &["model"]),
];
const TYPES: [(&str, &str); 28] = [
    ("image/png", "png"),
    ("image/jpeg", "jpg"),
    ("image/webp", "webp"),
    ("image/gif", "gif"),
    ("image/avif", "avif"),
    ("image/svg+xml", "svg"),
    ("video/mp4", "mp4"),
    ("video/webm", "webm"),
    ("video/quicktime", "mov"),
    ("audio/mpeg", "mp3"),
    ("audio/wav", "wav"),
    ("audio/mp4", "m4a"),
    ("audio/ogg", "ogg"),
    ("audio/flac", "flac"),
    ("audio/aac", "aac"),
    ("model/gltf-binary", "glb"),
    ("model/gltf+json", "gltf"),
    ("model/fbx", "fbx"),
    ("model/obj", "obj"),
    ("model/mtl", "mtl"),
    ("model/stl", "stl"),
    ("model/vnd.usdz+zip", "usdz"),
    ("model/3mf", "3mf"),
    ("model/ply", "ply"),
    ("model/splat", "splat"),
    ("application/x-blender", "blend"),
    ("application/zip", "zip"),
    ("application/json", "json"),
];

fn extension_of_type(mime: &str) -> Option<&'static str> {
    let known = TYPES.iter().find(|(t, _)| t.eq_ignore_ascii_case(mime));
    known.map(|(_, ext)| *ext)
}

fn is_url(s: &str) -> bool {
    let start = |p: &str| {
        s.get(..p.len())
            .is_some_and(|head| head.eq_ignore_ascii_case(p))
    };
    start("https://") || start("http://")
}

fn extension(s: &str) -> Option<String> {
    ((1..=10).contains(&s.len()) && s.bytes().all(|b| b.is_ascii_alphanumeric()))
        .then(|| s.to_ascii_lowercase())
}

fn url_extension(url: &str) -> Option<String> {
    let path = url.split(['?', '#']).next()?;
    extension(path.rsplit('/').next()?.rsplit_once('.')?.1)
}

/// The main artefact first, then the list of every file, the stills last.
fn rank(member: &str) -> usize {
    match MAIN.iter().position(|m| *m == member) {
        Some(i) => i,
        None if member == "outputs" => 20,
        None if STILLS.iter().any(|s| member.contains(s)) => 30,
        None => 10,
    }
}

/// The characters no file name keeps: what some system refuses, and what cannot be seen.
fn unsafe_char(c: char) -> bool {
    c.is_control()
        || "<>:\"|?*\u{fffd}\u{ad}\u{61c}\u{180e}\u{feff}".contains(c)
        || matches!(c, '\u{200b}'..='\u{200f}' | '\u{202a}'..='\u{202e}' | '\u{2060}'..='\u{206f}' | '\u{fff9}'..='\u{fffb}' | '\u{e0000}'..='\u{e007f}')
}

/// A name the server gave, as one harmless file name: no folder, no hidden file, no device name.
/// Everything else stays: other files of the result refer to this one by exactly this name.
fn safe(name: &str) -> String {
    let last = name.rsplit(['/', '\\']).next().unwrap_or_default();
    let s: String = last
        .chars()
        .skip(last.chars().count().saturating_sub(240))
        .map(|c| if unsafe_char(c) { '_' } else { c })
        .collect();
    let s = s
        .trim_start_matches(['.', '-', ' '])
        .trim_end_matches(['.', ' ']);
    let device = s.split('.').next().unwrap_or_default().to_ascii_lowercase();
    let numbered = device.len() == 4
        && (device.starts_with("com") || device.starts_with("lpt"))
        && device.ends_with(|c: char| c.is_ascii_digit());
    if numbered || ["con", "prn", "aux", "nul"].contains(&device.as_str()) {
        return format!("_{s}");
    }
    s.to_string()
}

fn slug(s: &str) -> String {
    let mut out = String::new();
    for c in s.chars() {
        if c.is_ascii_alphanumeric() {
            out.push(c);
        } else if !out.ends_with('-') {
            out.push('-');
        }
    }
    out.truncate(60);
    out.trim_matches('-').to_string()
}

/// `name`, or the first free `name-2.ext`, `name-3.ext` …; compared as a file system that ignores case
/// does.
fn unique(name: &str, taken: &mut HashSet<String>) -> String {
    let (stem, ext) = name.split_at(name.rfind('.').filter(|i| *i > 0).unwrap_or(name.len()));
    let mut out = name.to_string();
    let mut n = 2;
    while !taken.insert(out.to_lowercase()) {
        out = format!("{stem}-{n}{ext}");
        n += 1;
    }
    out
}

struct Found<'a> {
    listed: HashMap<&'a str, &'a Object>,
    formats: HashMap<&'a str, &'a str>,
    seen: HashSet<&'a str>,
    files: Vec<OutputFile>,
    given: Vec<String>,
}

impl<'a> Found<'a> {
    fn walk(&mut self, v: &'a Value, member: &str) {
        match v {
            Value::String(url) if is_url(url) => self.add(url, member),
            Value::Array(a) => a.iter().for_each(|x| self.walk(x, member)),
            Value::Object(m) => self.members(m, member),
            _ => {}
        }
    }

    fn members(&mut self, m: &'a Object, member: &str) {
        let mut keys: Vec<&String> = m
            .keys()
            .filter(|k| *k != "text" && *k != "description")
            .collect();
        keys.sort_by_key(|k| (rank(k), *k));
        for k in keys {
            self.walk(&m[k], if member.is_empty() { k } else { member });
        }
    }

    fn add(&mut self, url: &'a str, member: &str) {
        if !self.seen.insert(url) {
            return;
        }
        let mut file = OutputFile {
            url: url.to_string(),
            ..OutputFile::default()
        };
        let mut given = String::new();
        let mut format = None;
        if let Some(entry) = self.listed.get(url) {
            let text = |k: &str| {
                entry
                    .get(k)
                    .and_then(Value::as_str)
                    .filter(|s| !s.is_empty())
            };
            file.r#type = text("type").map(Into::into);
            file.role = text("role").map(Into::into);
            file.name = text("name").map(Into::into);
            file.index = entry.get("index").and_then(Value::as_u64);
            file.content_type = text("content_type").map(Into::into);
            file.size = entry.get("size").and_then(Value::as_u64);
            format = text("format").and_then(extension);
            given = safe(text("filename").unwrap_or_default());
        } else {
            let has = |parts: &[&str]| parts.iter().any(|p| member.contains(p));
            file.r#type = KINDS
                .iter()
                .find(|(_, parts)| has(parts))
                .map(|(kind, _)| kind.to_string());
            file.role = ["last_frame", "thumbnail"]
                .into_iter()
                .find(|role| member.contains(role))
                .map(Into::into);
        }
        file.format = format
            .or_else(|| self.formats.get(url).and_then(|f| extension(f)))
            .or_else(|| url_extension(url))
            .or_else(|| extension_of_type(file.content_type.as_deref()?).map(Into::into));
        self.files.push(file);
        self.given.push(given);
    }
}

pub(crate) fn output_files(output: &Object) -> Vec<OutputFile> {
    let mut found = Found {
        listed: HashMap::new(),
        formats: HashMap::new(),
        seen: HashSet::new(),
        files: Vec::new(),
        given: Vec::new(),
    };
    for entry in output
        .get("outputs")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter_map(Value::as_object)
    {
        if let Some(url) = entry.get("url").and_then(Value::as_str) {
            found.listed.entry(url).or_insert(entry);
        }
    }
    for (format, url) in output
        .get("model_urls")
        .and_then(Value::as_object)
        .into_iter()
        .flatten()
    {
        if let Some(url) = url.as_str() {
            found.formats.insert(url, format);
        }
    }
    found.members(output, "");

    let Found {
        mut files, given, ..
    } = found;
    let mut taken = HashSet::new();
    // The names the API gives come first: the files that use them refer to each other.
    for (file, given) in files.iter_mut().zip(&given) {
        if !given.is_empty() {
            file.filename = unique(given, &mut taken);
        }
    }
    for file in files.iter_mut().filter(|f| f.filename.is_empty()) {
        let kind = match file.r#type.as_deref() {
            Some("3d") => "model",
            kind => kind.unwrap_or_default(),
        };
        let mut name = slug(file.role.as_deref().unwrap_or(kind));
        if name.is_empty() {
            name.push_str("file");
        }
        let which = slug(file.name.as_deref().unwrap_or_default());
        if !which.is_empty() {
            name = format!("{name}-{which}");
        }
        if let Some(i) = file.index {
            name = format!("{name}-{}", i.saturating_add(1));
        }
        if let Some(ext) = &file.format {
            name = format!("{name}.{ext}");
        }
        file.filename = unique(&name, &mut taken);
    }
    files
}

/// The file already saved at `path`, when there is one.
async fn existing(file: &OutputFile, path: &Path) -> Option<SavedFile> {
    let m = tokio::fs::metadata(path).await.ok()?;
    m.is_file().then(|| SavedFile {
        file: file.clone(),
        path: path.to_path_buf(),
        bytes: m.len(),
        skipped: true,
    })
}

impl Tasks<'_> {
    /// Streams every result file of a succeeded task into `directory/<task id>/`, under the names of
    /// [`Task::output_files`]. A file already there is kept, so a second call fetches only what is
    /// missing; a link that has expired is renewed. Fails with [`Error::Download`] when a file could
    /// not be saved: the others are kept.
    pub async fn download_all(
        &self,
        task: &Task,
        directory: impl AsRef<Path>,
    ) -> Result<Vec<SavedFile>> {
        let id = &task.id;
        if task.status != TaskStatus::Succeeded {
            return Err(Error::invalid(format!(
                "task {id} is {}; only succeeded tasks have results",
                task.status
            )));
        }
        let mut files = task.output_files();
        if files.is_empty() {
            return Err(Error::invalid(format!(
                "task {id} has no result files{}",
                if task.output_expired {
                    ": they have expired"
                } else {
                    ""
                }
            )));
        }
        let plain = |b: u8| b.is_ascii_alphanumeric() || b == b'_' || b == b'-';
        if id.is_empty() || !id.bytes().all(plain) {
            return Err(Error::invalid(format!("not a task id: {id:?}")));
        }
        let folder = directory.as_ref().join(id);
        tokio::fs::create_dir_all(&folder).await?;
        let (mut saved, mut failed) = (Vec::new(), Vec::new());
        let mut renewable = true;
        for i in 0..files.len() {
            let mut result = self.save_file(&files[i], &folder).await;
            let refused = result.as_ref().err().and_then(Error::api);
            if renewable && refused.is_some_and(|e| matches!(e.status, 403 | 404 | 410)) {
                // A signed link lives shorter than its file: reading the task again gives a new one.
                let old = files[i].url.clone();
                let fresh = match self.get(id).await {
                    Ok(current) => current.output_files(),
                    Err(_) => Vec::new(),
                };
                for file in &mut files {
                    if let Some(f) = fresh.iter().find(|f| f.filename == file.filename) {
                        file.clone_from(f);
                    }
                }
                renewable = files[i].url != old;
                if renewable {
                    result = self.save_file(&files[i], &folder).await;
                }
            }
            match result {
                Ok(done) => saved.push(done),
                Err(e) => failed.push((files[i].clone(), e)),
            }
        }
        if failed.is_empty() {
            return Ok(saved);
        }
        Err(Error::Download(Box::new(DownloadError {
            task_id: id.clone(),
            saved,
            failed,
        })))
    }

    async fn save_file(&self, file: &OutputFile, folder: &Path) -> Result<SavedFile> {
        let mut path = folder.join(&file.filename);
        if let Some(done) = existing(file, &path).await {
            return Ok(done);
        }
        let response = self.fetch(&file.url).await?;
        if file.format.is_none() {
            let mime = response.content_type().unwrap_or_default();
            let mime = mime.split(';').next().unwrap_or_default().trim();
            if let Some(ext) = extension_of_type(mime) {
                path = folder.join(format!("{}.{ext}", file.filename));
                if let Some(done) = existing(file, &path).await {
                    return Ok(done);
                }
            }
        }
        Ok(SavedFile {
            file: file.clone(),
            bytes: response.save(&path).await?,
            path,
            skipped: false,
        })
    }
}
