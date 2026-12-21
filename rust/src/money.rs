//! USD amounts: parse the API's decimal strings into integer nano-dollars and format them back.

use crate::error::{Error, Result};

/// Parses a USD decimal string (a cost, balance or price) into integer nano-dollars:
/// `to_nano_usd("1.3955") == Ok(1_395_500_000)`. Sum amounts this way, never with floats.
pub fn to_nano_usd(amount: &str) -> Result<i64> {
    let bad = || Error::invalid(format!("not a USD amount: {amount:?}"));
    let s = amount.trim();
    let (negative, s) = match s.strip_prefix('-') {
        Some(rest) => (true, rest),
        None => (false, s),
    };
    let (whole, frac) = s.split_once('.').unwrap_or((s, ""));
    let digits = |p: &str| !p.is_empty() && p.bytes().all(|b| b.is_ascii_digit());
    if !digits(whole) || (s.contains('.') && !digits(frac)) || frac.len() > 9 {
        return Err(bad());
    }
    let whole: i64 = whole.parse().map_err(|_| bad())?;
    if whole > 9_223_372_035 {
        return Err(Error::invalid(format!(
            "USD amount out of range: {amount:?}"
        )));
    }
    let frac: i64 = format!("{frac:0<9}").parse().map_err(|_| bad())?;
    let v = whole * 1_000_000_000 + frac;
    Ok(if negative { -v } else { v })
}

/// Formats nano-dollars like the platform: 4 decimals, rounded up to the next $0.0001.
pub fn format_usd(nano: i64) -> String {
    const STEP: i64 = 100_000;
    let mut units = nano / STEP;
    if nano % STEP != 0 && nano > 0 {
        units += 1;
    }
    let sign = if units < 0 { "-" } else { "" };
    let units = units.unsigned_abs();
    format!("{sign}{}.{:04}", units / 10_000, units % 10_000)
}
