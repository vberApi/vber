//! `multipart/form-data` bodies, encoded once so that every retry sends the same bytes.

use std::collections::BTreeMap;

use bytes::Bytes;
use serde_json::Value;

use crate::params::{Extra, FileData};

/// Encodes text fields (empty ones skipped, in name order), extra members not already named (JSON
/// for anything but a string) and file parts (in field-name order). Returns the body and its
/// content type.
pub(crate) fn encode(
    fields: &BTreeMap<&str, Option<String>>,
    extra: &Extra,
    files: &BTreeMap<&str, Vec<&FileData>>,
) -> (Bytes, String) {
    let mut mark = [0u8; 12];
    if getrandom::fill(&mut mark).is_err() {
        mark = *b"vber-sdk-mpb";
    }
    let boundary = format!("vber-{}", crate::webhooks::hex(&mark));
    let mut out: Vec<u8> = Vec::new();
    let text = |out: &mut Vec<u8>, name: &str, value: &str| {
        out.extend_from_slice(
            format!(
                "--{boundary}\r\nContent-Disposition: form-data; name=\"{}\"\r\n\r\n",
                clean(name)
            )
            .as_bytes(),
        );
        out.extend_from_slice(value.as_bytes());
        out.extend_from_slice(b"\r\n");
    };
    for (name, value) in fields {
        if let Some(v) = value.as_deref().filter(|v| !v.is_empty()) {
            text(&mut out, name, v);
        }
    }
    for (name, value) in extra {
        // Named fields win, but only when set: `extra["n"]` is sent when `n` is None.
        let named = fields.get(name.as_str()).and_then(|v| v.as_deref());
        if named.is_some_and(|v| !v.is_empty()) {
            continue;
        }
        let v = match value {
            Value::String(s) => s.clone(),
            other => other.to_string(),
        };
        text(&mut out, name, &v);
    }
    for (name, parts) in files {
        for (i, f) in parts.iter().enumerate() {
            let filename = f
                .filename
                .clone()
                .filter(|n| !n.is_empty())
                .unwrap_or_else(|| format!("{name}-{}", i + 1));
            let ctype = f
                .content_type
                .as_deref()
                .filter(|c| !c.is_empty())
                .unwrap_or("application/octet-stream");
            out.extend_from_slice(
                format!(
                    "--{boundary}\r\nContent-Disposition: form-data; name=\"{}\"; filename=\"{}\"\r\nContent-Type: {}\r\n\r\n",
                    clean(name),
                    clean(&filename),
                    clean(ctype)
                )
                .as_bytes(),
            );
            out.extend_from_slice(&f.data);
            out.extend_from_slice(b"\r\n");
        }
    }
    out.extend_from_slice(format!("--{boundary}--\r\n").as_bytes());
    (
        out.into(),
        format!("multipart/form-data; boundary={boundary}"),
    )
}

/// A header parameter without the characters that would end it.
fn clean(s: &str) -> String {
    s.chars()
        .filter(|c| !matches!(c, '"' | '\r' | '\n'))
        .collect()
}
