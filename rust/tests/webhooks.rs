mod common;

use std::time::Duration;

use common::fixture;
use reqwest::header::{HeaderMap, HeaderValue};
use vber::*;

struct Vector {
    secret: String,
    retired: String,
    ts: i64,
    event_id: String,
    body: String,
    sig: String,
    rotating: String,
    tampered: String,
}

fn vector() -> Vector {
    let v = fixture("webhook");
    let s = |k: &str| v[k].as_str().unwrap().to_string();
    Vector {
        secret: s("secret"),
        retired: s("retired_secret"),
        ts: v["timestamp"].as_i64().unwrap(),
        event_id: s("event_id"),
        body: s("body"),
        sig: s("signature"),
        rotating: s("signature_rotating"),
        tampered: s("signature_tampered"),
    }
}

#[test]
fn webhook_vector() {
    let v = vector();
    let at = VerifyOptions {
        now: Some(v.ts),
        ..Default::default()
    };
    let ev = verify_webhook(v.body.as_bytes(), &v.sig, &[&v.secret], at).unwrap();
    assert_eq!(
        (ev.id.as_str(), ev.r#type.as_str()),
        (v.event_id.as_str(), "task.succeeded")
    );
    let task = ev.task().unwrap();
    assert!(!task.id.is_empty());
    assert_eq!(task.status, TaskStatus::Succeeded);
    for sec in [&v.secret, &v.retired] {
        verify_webhook(v.body.as_bytes(), &v.rotating, &[sec], at).unwrap();
    }
    verify_webhook(v.body.as_bytes(), &v.sig, &["whsec_other", &v.secret], at).unwrap();

    let spaced = format!("{} ", v.body);
    let bad: [(&str, &str, &str); 6] = [
        (&v.body, &v.tampered, &v.secret),
        (&spaced, &v.sig, &v.secret),
        (&v.body, &v.sig, "whsec_wrong"),
        (&v.body, "", &v.secret),
        (&v.body, "v1=abc", &v.secret),
        (&v.body, &v.sig, ""),
    ];
    for (body, sig, secret) in bad {
        let err = verify_webhook(body.as_bytes(), sig, &[secret], at).unwrap_err();
        assert!(
            matches!(err, Error::WebhookVerification(_)),
            "accepted {sig:?}: {err}"
        );
    }
    let stale = VerifyOptions {
        now: Some(v.ts + 301),
        ..Default::default()
    };
    let err = verify_webhook(v.body.as_bytes(), &v.sig, &[&v.secret], stale).unwrap_err();
    assert!(err.to_string().contains("tolerance"), "{err}");
    let wide = VerifyOptions {
        now: Some(v.ts + 301),
        tolerance: Some(Duration::from_secs(600)),
        ..Default::default()
    };
    verify_webhook(v.body.as_bytes(), &v.sig, &[&v.secret], wide).unwrap();
    verify_webhook(
        v.body.as_bytes(),
        &v.sig,
        &[&v.secret],
        VerifyOptions {
            ignore_tolerance: true,
            ..Default::default()
        },
    )
    .unwrap();

    assert_eq!(sign_webhook(v.body.as_bytes(), &v.secret, v.ts), v.sig);

    // A forged timestamp at the edge of i64 is refused, never an overflow panic.
    for forged in [
        "t=-9223372036854775808,v1=00",
        "t=9223372036854775807,v1=00",
    ] {
        let err = verify_webhook(v.body.as_bytes(), forged, &[&v.secret], at).unwrap_err();
        assert!(matches!(err, Error::WebhookVerification(_)), "{err}");
    }
    let forever = VerifyOptions {
        now: Some(v.ts + 10_000_000),
        tolerance: Some(Duration::MAX),
        ..Default::default()
    };
    verify_webhook(v.body.as_bytes(), &v.sig, &[&v.secret], forever).unwrap();
    // Hex digits only: a sign is not part of a signature.
    let signed = v.sig.split_once("v1=").unwrap().1;
    let plus = format!("t={},v1=+{}", v.ts, &signed[1..]);
    assert!(verify_webhook(v.body.as_bytes(), &plus, &[&v.secret], at).is_err());

    let c = Client::builder()
        .anonymous()
        .webhook_secret(&v.secret)
        .build()
        .unwrap();
    let mut h = HeaderMap::new();
    h.insert(SIGNATURE_HEADER, HeaderValue::from_str(&v.sig).unwrap());
    c.webhooks()
        .verify_headers(v.body.as_bytes(), &h, at)
        .unwrap();
    let rotated = Client::builder()
        .anonymous()
        .webhook_secrets([v.retired.as_str()])
        .build()
        .unwrap();
    rotated
        .webhooks()
        .verify(v.body.as_bytes(), &v.rotating, at)
        .unwrap();
    assert!(
        rotated
            .webhooks()
            .verify(v.body.as_bytes(), &v.sig, at)
            .is_err()
    );
}

#[test]
fn money() {
    for (input, want) in [
        ("1.3955", 1_395_500_000),
        ("0.1289652", 128_965_200),
        ("-4.2310", -4_231_000_000),
        ("7", 7_000_000_000),
    ] {
        assert_eq!(to_nano_usd(input).unwrap(), want, "{input}");
    }
    for bad in [
        "1e3",
        "0.1234567891",
        "",
        "99999999999999",
        "1.",
        ".5",
        "--1",
        "+1",
    ] {
        assert!(to_nano_usd(bad).is_err(), "{bad:?} accepted");
    }
    for (nano, want) in [
        (1_395_500_000, "1.3955"),
        (1_395_400_001, "1.3955"),
        (0, "0.0000"),
        (-4_231_000_000, "-4.2310"),
        (1, "0.0001"),
    ] {
        assert_eq!(format_usd(nano), want, "{nano}");
    }
}

#[test]
fn sse_parser_edges() {
    let mut p = SseParser::new();
    // Split mid-line and between CR and LF, as chunks arrive off the network.
    for part in [
        ": keep-alive\r",
        "\nevent: message_start\r\ndata: {\"a\":1}\r\n\r",
        "\ndata: line1\ndata: line2\n\ndata: tail",
    ] {
        p.push(part.as_bytes());
    }
    p.finish();
    let mut got = Vec::new();
    while let Some(ev) = p.next_event() {
        got.push((ev.event, ev.data));
    }
    let want = [
        ("message_start", "{\"a\":1}"),
        ("", "line1\nline2"),
        ("", "tail"),
    ];
    assert_eq!(got.len(), want.len(), "{got:?}");
    for (g, w) in got.iter().zip(want) {
        assert_eq!((g.0.as_str(), g.1.as_str()), w);
    }
}
