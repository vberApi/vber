//! Webhook signatures: `X-Vber-Signature: t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>`,
//! with one `v1` per active secret during a rotation.

use std::time::{Duration, SystemTime, UNIX_EPOCH};

use hmac::{Hmac, Mac};
use reqwest::header::HeaderMap;
use sha2::Sha256;

use crate::error::{Error, Result};
use crate::types::WebhookEvent;

/// The webhook signature header.
pub const SIGNATURE_HEADER: &str = "X-Vber-Signature";

/// How long after its timestamp a signature is accepted, either way (replays and clock skew).
pub const DEFAULT_TOLERANCE: Duration = Duration::from_secs(300);

/// Tunes verification.
#[derive(Debug, Clone, Copy, Default)]
pub struct VerifyOptions {
    /// The maximum age of the signature timestamp (default 5 minutes).
    pub tolerance: Option<Duration>,
    /// Accept a signature of any age (tests of stored deliveries only).
    pub ignore_tolerance: bool,
    /// Overrides the clock, in Unix seconds (tests).
    pub now: Option<i64>,
}

type HmacSha256 = Hmac<Sha256>;

pub(crate) fn hex(bytes: &[u8]) -> String {
    const DIGITS: &[u8; 16] = b"0123456789abcdef";
    let mut s = String::with_capacity(bytes.len() * 2);
    for b in bytes {
        s.push(DIGITS[(b >> 4) as usize] as char);
        s.push(DIGITS[(b & 15) as usize] as char);
    }
    s
}

fn unhex(s: &str) -> Option<Vec<u8>> {
    if s.len() % 2 != 0 || !s.bytes().all(|b| b.is_ascii_hexdigit()) {
        return None;
    }
    (0..s.len())
        .step_by(2)
        .map(|i| u8::from_str_radix(s.get(i..i + 2)?, 16).ok())
        .collect()
}

fn mac(secret: &str, ts: &str, payload: &[u8]) -> HmacSha256 {
    let mut m =
        HmacSha256::new_from_slice(secret.as_bytes()).expect("HMAC takes a key of any length");
    m.update(ts.as_bytes());
    m.update(b".");
    m.update(payload);
    m
}

fn fail(m: &str) -> Error {
    Error::WebhookVerification(m.to_string())
}

/// Checks a signature header over the RAW body and decodes the event. Pass the body exactly as
/// received. Deliveries are at-least-once: de-duplicate on `X-Event-Id` (= the event's `id`).
pub fn verify_webhook<S: AsRef<str>>(
    payload: &[u8],
    signature: &str,
    secrets: &[S],
    opts: VerifyOptions,
) -> Result<WebhookEvent> {
    let keys: Vec<&str> = secrets
        .iter()
        .map(AsRef::as_ref)
        .filter(|s| !s.is_empty())
        .collect();
    if keys.is_empty() {
        return Err(fail(
            "no webhook secret (ClientBuilder::webhook_secret or VBER_WEBHOOK_SECRET)",
        ));
    }
    if signature.is_empty() {
        return Err(fail("missing X-Vber-Signature header"));
    }
    let mut ts = "";
    let mut candidates = Vec::new();
    for part in signature.split(',') {
        let (k, v) = part.trim().split_once('=').unwrap_or((part.trim(), ""));
        match k {
            "t" => ts = v,
            "v1" if !v.is_empty() => candidates.push(v.to_ascii_lowercase()),
            _ => {}
        }
    }
    let sec: i64 = match ts.parse() {
        Ok(s) if !candidates.is_empty() => s,
        _ => return Err(fail("malformed signature header")),
    };
    if !opts.ignore_tolerance {
        let tolerance = opts.tolerance.unwrap_or(DEFAULT_TOLERANCE).as_secs();
        let now = opts.now.unwrap_or_else(|| {
            SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .map(|d| d.as_secs() as i64)
                .unwrap_or(0)
        });
        // abs_diff: a forged `t=` (i64::MIN) must be refused, never overflow.
        if now.abs_diff(sec) > tolerance {
            return Err(fail(
                "signature timestamp is outside the tolerance (replayed or clock skew)",
            ));
        }
    }
    let mut ok = false;
    for key in &keys {
        for c in &candidates {
            // verify_slice compares in constant time.
            if let Some(sig) = unhex(c) {
                ok |= mac(key, ts, payload).verify_slice(&sig).is_ok();
            }
        }
    }
    if !ok {
        return Err(fail("signature does not match"));
    }
    serde_json::from_slice(payload).map_err(|_| fail("the signed body is not JSON"))
}

/// A signature header for `payload` at `unix_seconds`, for tests of your own webhook handler.
pub fn sign_webhook(payload: &[u8], secret: &str, unix_seconds: i64) -> String {
    let ts = unix_seconds.to_string();
    let sig = mac(secret, &ts, payload).finalize().into_bytes();
    format!("t={ts},v1={}", hex(&sig))
}

/// The verifier bound to the client's webhook secret(s).
#[derive(Debug, Clone)]
pub struct Webhooks<'a> {
    pub(crate) secrets: &'a [String],
}

impl Webhooks<'_> {
    /// Checks a delivery with the client's secret(s).
    pub fn verify(
        &self,
        payload: &[u8],
        signature: &str,
        opts: VerifyOptions,
    ) -> Result<WebhookEvent> {
        verify_webhook(payload, signature, self.secrets, opts)
    }

    /// Reads the signature header(s) of an incoming request; `payload` is its raw body.
    pub fn verify_headers(
        &self,
        payload: &[u8],
        headers: &HeaderMap,
        opts: VerifyOptions,
    ) -> Result<WebhookEvent> {
        let joined = headers
            .get_all(SIGNATURE_HEADER)
            .iter()
            .filter_map(|v| v.to_str().ok())
            .collect::<Vec<_>>()
            .join(",");
        verify_webhook(payload, &joined, self.secrets, opts)
    }
}
