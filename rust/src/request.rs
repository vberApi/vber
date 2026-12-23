//! The transport: one call with its retries, the response meta, and the decoding of JSON bodies.

use std::time::Duration;

use bytes::Bytes;
use reqwest::header::{HeaderMap, HeaderName, HeaderValue};
use reqwest::{Method, StatusCode, Url};
use serde::de::DeserializeOwned;
use tokio::time::{sleep, timeout_at};

use crate::error::{ApiError, Error, ErrorKind, IN_PROGRESS, Result, header, parse_retry_after};
use crate::types::{ConcurrencySlots, RateLimit, ResponseMeta, SetResponse};
use crate::{Client, RequestOptions};

pub(crate) struct Call {
    pub method: Method,
    /// An API path, or an absolute URL when `external`.
    pub path: String,
    pub query: Vec<(&'static str, String)>,
    /// The body and its content type.
    pub body: Option<(Bytes, String)>,
    pub headers: Vec<(String, String)>,
    /// CDN / pre-signed storage: no key, no default headers, no Idempotency-Key.
    pub external: bool,
    /// Keep the body open (streams, downloads).
    pub stream: bool,
    /// A 3xx is a success (the SDK follows it itself).
    pub redirect: bool,
}

impl Call {
    pub fn new(method: Method, path: impl Into<String>) -> Call {
        Call {
            method,
            path: path.into(),
            query: Vec::new(),
            body: None,
            headers: Vec::new(),
            external: false,
            stream: false,
            redirect: false,
        }
    }

    pub fn get(path: impl Into<String>) -> Call {
        Call::new(Method::GET, path)
    }

    pub fn post(path: impl Into<String>) -> Call {
        Call::new(Method::POST, path)
    }

    pub fn json(mut self, body: &impl serde::Serialize) -> Result<Call> {
        let bytes = serde_json::to_vec(body)
            .map_err(|e| Error::invalid(format!("encoding the request: {e}")))?;
        self.body = Some((bytes.into(), "application/json".into()));
        Ok(self)
    }

    pub fn query(mut self, key: &'static str, value: Option<impl ToString>) -> Call {
        if let Some(v) = value {
            let v = v.to_string();
            if !v.is_empty() {
                self.query.push((key, v));
            }
        }
        self
    }

    pub fn header(mut self, key: &str, value: &str) -> Call {
        self.headers.push((key.into(), value.into()));
        self
    }

    pub fn streaming(mut self) -> Call {
        self.stream = true;
        self
    }
}

/// What a successful call produced: the open response of a stream, or the buffered body.
pub(crate) struct Sent {
    pub response: Option<reqwest::Response>,
    pub body: Bytes,
    pub meta: ResponseMeta,
}

/// How long one call goes on repeating a request answered `request_in_progress`: the API's own limit
/// on a synchronous call, after which the first attempt has ended either way (2 s in unit tests).
const IN_PROGRESS_WAIT: Duration = Duration::from_secs(if cfg!(test) { 2 } else { 600 });

fn retryable(e: &ApiError) -> bool {
    if e.limit_is_zero() {
        return false;
    }
    match e.status {
        409 => e.code.is_empty() || e.code == IN_PROGRESS,
        429 | 503 => true,
        _ => false,
    }
}

pub(crate) fn user_agent() -> String {
    format!(
        "vber-sdk-rust/{} (rust; {}/{})",
        crate::VERSION,
        std::env::consts::OS,
        std::env::consts::ARCH
    )
}

pub(crate) fn idempotency_key() -> String {
    let mut b = [0u8; 16];
    random(&mut b);
    b[6] = (b[6] & 0x0f) | 0x40;
    b[8] = (b[8] & 0x3f) | 0x80;
    let h = crate::webhooks::hex(&b);
    format!(
        "sdk-{}-{}-{}-{}-{}",
        &h[0..8],
        &h[8..12],
        &h[12..16],
        &h[16..20],
        &h[20..]
    )
}

fn random(buf: &mut [u8]) {
    // getrandom fails only on platforms without an entropy source; fall back to the clock there.
    if getrandom::fill(buf).is_err() {
        let n = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_nanos())
            .unwrap_or(0);
        for (i, x) in buf.iter_mut().enumerate() {
            *x = (n >> ((i % 16) * 8)) as u8 ^ (i as u8).wrapping_mul(151);
        }
    }
}

/// 0.5 s · 2^attempt, at most 8 s, minus up to 25 % jitter.
pub(crate) fn backoff(attempt: u32) -> Duration {
    let base = (0.5 * 2f64.powi(attempt.min(16) as i32)).min(8.0);
    let mut b = [0u8; 2];
    random(&mut b);
    let jitter = f64::from(u16::from_le_bytes(b)) / f64::from(u16::MAX) * 0.25;
    Duration::from_secs_f64(base * (1.0 - jitter))
}

fn meta_of(status: StatusCode, h: &HeaderMap, key: Option<&str>) -> ResponseMeta {
    let int = |name: &str| {
        header(h, name)
            .and_then(|v| v.parse::<i64>().ok())
            .unwrap_or(0)
    };
    let rate_limit = header(h, "x-ratelimit-limit").map(|_| RateLimit {
        limit: int("x-ratelimit-limit"),
        remaining: int("x-ratelimit-remaining"),
        reset: int("x-ratelimit-reset"),
    });
    let concurrency = header(h, "x-concurrency-limit").map(|_| ConcurrencySlots {
        limit: int("x-concurrency-limit"),
        remaining: int("x-concurrency-remaining"),
    });
    ResponseMeta {
        status: status.as_u16(),
        request_id: header(h, "x-request-id"),
        cost: header(h, "x-cost"),
        rate_limit,
        concurrency,
        idempotency_key: key.map(str::to_string),
        headers: h.clone(),
    }
}

fn set(h: &mut HeaderMap, k: &str, v: &str) -> Result<()> {
    let name = HeaderName::from_bytes(k.as_bytes())
        .map_err(|_| Error::invalid(format!("invalid header name {k:?}")))?;
    let value = HeaderValue::from_str(v)
        .map_err(|_| Error::invalid(format!("invalid value of header {k}")))?;
    h.insert(name, value);
    Ok(())
}

pub(crate) fn connection(
    timeout: bool,
    source: Option<reqwest::Error>,
    idempotency_key: Option<String>,
) -> Error {
    Error::Connection {
        timeout: timeout || source.as_ref().is_some_and(reqwest::Error::is_timeout),
        source: source.map(host_only),
        task_id: None,
        idempotency_key,
    }
}

/// The error with its URL cut down to the origin: reqwest prints the whole URL, and that of a
/// result file or a pre-signed upload carries its signature in the query.
fn host_only(e: reqwest::Error) -> reqwest::Error {
    let origin = e
        .url()
        .and_then(|u| Url::parse(&u.origin().ascii_serialization()).ok());
    match origin {
        Some(o) => e.without_url().with_url(o),
        None => e.without_url(),
    }
}

impl Client {
    /// Sends a call with retries. A buffered call returns its body; a stream call its open response.
    pub(crate) async fn send(&self, call: Call, o: &RequestOptions) -> Result<Sent> {
        let cfg = &self.inner;
        let retries = o.max_retries.unwrap_or(cfg.max_retries);
        let mut timeout = o.timeout.filter(|d| !d.is_zero()).unwrap_or(cfg.timeout);
        if let Some(w) = o.wait {
            // The attempt must outlast the server-side wait, or a created task is reported as a timeout.
            timeout = timeout.max(Duration::from_secs(u64::from(w) + 15));
        }

        let mut url = if call.external {
            Url::parse(&call.path)
                .map_err(|_| Error::invalid(format!("refusing the address {:?}", call.path)))?
        } else {
            Url::parse(&format!("{}{}", cfg.base_url, call.path))
                .map_err(|_| Error::invalid(format!("bad path {:?}", call.path)))?
        };
        if !matches!(url.scheme(), "http" | "https") {
            return Err(Error::invalid(format!("refusing the address {url}")));
        }
        if !call.query.is_empty() {
            let mut q = url.query_pairs_mut();
            for (k, v) in &call.query {
                q.append_pair(k, v);
            }
        }

        let mut h = HeaderMap::new();
        set(&mut h, "user-agent", &user_agent())?;
        let mut key = None;
        if !call.external {
            set(&mut h, "accept", "application/json")?;
            for (k, v) in &cfg.headers {
                set(&mut h, k, v)?;
            }
            if let Some(api_key) = &cfg.api_key {
                set(&mut h, "authorization", &format!("Bearer {api_key}"))?;
            }
            if call.method == Method::POST {
                let k = o.idempotency_key.clone().unwrap_or_else(idempotency_key);
                set(&mut h, "idempotency-key", &k)?;
                key = Some(k);
            }
            if let Some(w) = o.wait {
                set(&mut h, "prefer", &format!("wait={w}"))?;
            }
        }
        for (k, v) in call.headers.iter().chain(o.headers.iter()) {
            set(&mut h, k, v)?;
        }
        if let Some((_, ctype)) = &call.body {
            if !ctype.is_empty() && !h.contains_key("content-type") {
                set(&mut h, "content-type", ctype)?;
            }
        }

        let mut attempt = 0u32;
        // How often, and for how long in all, the call has waited for its first attempt to finish.
        let mut busy = 0u32;
        let mut waited = Duration::ZERO;
        loop {
            let last = attempt >= retries;
            let mut deadline = crate::time::deadline(timeout);
            let mut req = cfg
                .http
                .request(call.method.clone(), url.clone())
                .headers(h.clone());
            if let Some((bytes, _)) = &call.body {
                req = req.body(bytes.clone());
            }
            if o.wait.is_some() {
                // Over a shorter `timeout` of the caller's own HTTP client settings.
                req = req.timeout(timeout);
            }
            let sent = if call.stream {
                Ok(req.send().await)
            } else {
                timeout_at(deadline, req.send()).await
            };
            let resp = match sent {
                Ok(Ok(r)) => r,
                failed => {
                    if !last {
                        sleep(backoff(attempt)).await;
                        attempt += 1;
                        continue;
                    }
                    return Err(match failed {
                        Ok(Err(e)) => connection(false, Some(e), key),
                        _ => connection(true, None, key),
                    });
                }
            };
            let status = resp.status();
            let headers = resp.headers().clone();
            let meta = meta_of(status, &headers, key.as_deref());
            let ok = status.is_success() || (call.redirect && status.is_redirection());
            if ok && call.stream {
                return Ok(Sent {
                    response: Some(resp),
                    body: Bytes::new(),
                    meta,
                });
            }
            if call.stream {
                // Refused: what is left to read is an ordinary error body.
                deadline = crate::time::deadline(timeout);
            }
            let body = match timeout_at(deadline, resp.bytes()).await {
                Ok(Ok(b)) => b,
                failed => {
                    if !last {
                        sleep(backoff(attempt)).await;
                        attempt += 1;
                        continue;
                    }
                    return Err(match failed {
                        Ok(Err(e)) => connection(false, Some(e), key),
                        _ => connection(true, None, key),
                    });
                }
            };
            if ok {
                return Ok(Sent {
                    response: None,
                    body,
                    meta,
                });
            }
            // A result download from, or an upload to, a CDN or storage host (not the API's origin).
            let foreign = call.external
                && Url::parse(&cfg.base_url)
                    .ok()
                    .is_none_or(|b| b.origin() != url.origin());
            let mut err = if foreign {
                storage_error(status.as_u16(), &call.method, &url, headers)
            } else {
                ApiError::from_response(status.as_u16(), body, headers)
            };
            err.idempotency_key.clone_from(&key);
            if key.is_some() && retries > 0 && err.status == 409 && err.code == IN_PROGRESS {
                // An earlier attempt is still running. Giving up here loses its result, and running
                // the call again under a new key pays for it twice: wait for it, outside the retry
                // count.
                let told = err.retry_after.filter(|d| !d.is_zero());
                let delay = told.unwrap_or_else(|| backoff(busy));
                if told.is_some_and(|d| d > cfg.max_retry_delay)
                    || waited.saturating_add(delay) > IN_PROGRESS_WAIT
                {
                    return Err(err.into());
                }
                sleep(delay).await;
                waited += delay;
                busy += 1;
                continue;
            }
            if !last {
                let delay = if call.external {
                    status.is_server_error().then(|| backoff(attempt))
                } else if retryable(&err) {
                    match err.retry_after {
                        Some(d) if d <= cfg.max_retry_delay => Some(d),
                        Some(_) => None,
                        None if header(&err.headers, "retry-after").is_some() => {
                            Some(Duration::ZERO)
                        }
                        None => Some(backoff(attempt)),
                    }
                } else {
                    None
                };
                if let Some(d) = delay {
                    sleep(d).await;
                    attempt += 1;
                    continue;
                }
            }
            return Err(err.into());
        }
    }

    /// Sends a call and decodes its JSON body into `T`, with the response meta attached.
    pub(crate) async fn json<T: DeserializeOwned + SetResponse>(
        &self,
        call: Call,
        o: &RequestOptions,
    ) -> Result<T> {
        let sent = self.send(call, o).await?;
        decode(sent.body, sent.meta)
    }
}

pub(crate) fn decode<T: DeserializeOwned + SetResponse>(
    body: Bytes,
    meta: ResponseMeta,
) -> Result<T> {
    let text: &[u8] = if body.is_empty() { b"{}" } else { &body };
    let mut out: T = serde_json::from_slice(text).map_err(|source| Error::Decode {
        request_id: meta.request_id.clone(),
        source,
        task_id: None,
        idempotency_key: meta.idempotency_key.clone(),
    })?;
    out.set_response(meta, body);
    Ok(out)
}

/// A path segment for an id: refused when empty, percent-encoded otherwise.
pub(crate) fn path_id(id: &str) -> Result<String> {
    if id.is_empty() {
        return Err(Error::invalid("an id is required"));
    }
    let mut out = String::with_capacity(id.len());
    for b in id.bytes() {
        if b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'~') {
            out.push(b as char);
        } else {
            out.push_str(&format!("%{b:02X}"));
        }
    }
    Ok(out)
}

/// The error of a CDN or storage host: classified by status, its body (storage XML naming the
/// bucket and key) kept out of the error; the message names the host only.
fn storage_error(status: u16, method: &Method, url: &Url, headers: HeaderMap) -> ApiError {
    let host = shown_host(url);
    let message = if method == Method::GET {
        format!("could not download the file: HTTP {status} from {host}")
    } else {
        format!("could not upload the file: HTTP {status} to {host}")
    };
    let mut err = ApiError::local(status, message, ErrorKind::of_status(status));
    err.retry_after = header(&headers, "retry-after").and_then(|v| parse_retry_after(&v));
    err.headers = headers;
    err
}

/// The host named in a transfer error: the lowercased host name, plus `:port` only when the port
/// is not the scheme's default (`Url` already lowercases the one and drops the other).
pub(crate) fn shown_host(url: &Url) -> String {
    match url.port() {
        Some(port) => format!("{}:{port}", url.host_str().unwrap_or_default()),
        None => url.host_str().unwrap_or_default().to_owned(),
    }
}

pub(crate) fn not_found(status: u16, message: &str) -> Error {
    ApiError::local(status, message, ErrorKind::NotFound).into()
}

#[cfg(test)]
mod tests {
    use super::*;

    /// The host named in a transfer error is the same in every SDK: the lowercased host name,
    /// plus `:port` only when the port is not the scheme's default.
    #[test]
    fn transfer_errors_name_the_host_the_same_way_in_every_sdk() {
        for (url, host) in [
            ("HTTPS://CDN.Example:443/x", "cdn.example"),
            ("https://cdn.example:8443/x", "cdn.example:8443"),
            ("http://CDN.example:80/x", "cdn.example"),
            ("http://cdn.example:443/x", "cdn.example:443"),
            ("http://localhost:59100/x", "localhost:59100"),
            ("https://[2001:DB8::1]:443/x", "[2001:db8::1]"),
            ("http://[2001:db8::1]:8080/x", "[2001:db8::1]:8080"),
            ("https://user:pw@Storage.Test/x", "storage.test"),
        ] {
            let u = Url::parse(url).unwrap();
            let get = storage_error(404, &Method::GET, &u, HeaderMap::new());
            assert_eq!(
                get.message,
                format!("could not download the file: HTTP 404 from {host}"),
                "{url}"
            );
            let put = storage_error(403, &Method::PUT, &u, HeaderMap::new());
            assert_eq!(
                put.message,
                format!("could not upload the file: HTTP 403 to {host}"),
                "{url}"
            );
        }
    }
}
