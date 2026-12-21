//! Time helpers: deadlines that cannot overflow, and the HTTP dates of `Retry-After`.

use std::time::Duration;
use tokio::time::Instant;

/// `Instant::now() + d`, saturating: `Duration::MAX` ("no limit") gives a deadline a century away
/// instead of panicking.
pub(crate) fn deadline(d: Duration) -> Instant {
    let now = Instant::now();
    now.checked_add(d)
        .or_else(|| now.checked_add(Duration::from_secs(100 * 365 * 86_400)))
        .unwrap_or(now)
}

fn month(name: &str) -> Option<i64> {
    let months = [
        "Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec",
    ];
    months.iter().position(|m| *m == name).map(|i| i as i64 + 1)
}

fn clock(s: &str) -> Option<(i64, i64, i64)> {
    let mut hms = s.split(':').map(|p| p.parse::<i64>().ok());
    let (h, m, sec) = (hms.next()??, hms.next()??, hms.next()??);
    (hms.next().is_none() && h <= 23 && m <= 59 && sec <= 60).then_some((h, m, sec))
}

/// Parses an HTTP date into Unix seconds, in the three forms HTTP allows (RFC 9110 §5.6.7):
/// IMF-fixdate `Sun, 06 Nov 1994 08:49:37 GMT`, RFC 850 `Sunday, 06-Nov-94 08:49:37 GMT` and
/// asctime `Sun Nov  6 08:49:37 1994`.
pub(crate) fn parse_http_date(s: &str) -> Option<i64> {
    let words: Vec<&str> = s.split_whitespace().collect();
    let (year, month, day, time) = match words.as_slice() {
        [wd, d, mon, y, time, "GMT"] if wd.ends_with(',') => {
            (y.parse().ok()?, month(mon)?, d.parse().ok()?, *time)
        }
        [wd, date, time, "GMT"] if wd.ends_with(',') => {
            let mut p = date.split('-');
            let (d, mon, y) = (p.next()?, p.next()?, p.next()?);
            let y: i64 = y.parse().ok()?;
            // Two-digit years: RFC 9110 reads one more than 50 years ahead as the past century.
            let y = if y < 100 {
                if y < 70 { 2000 + y } else { 1900 + y }
            } else {
                y
            };
            (y, month(mon)?, d.parse().ok()?, *time)
        }
        [_, mon, d, time, y] => (y.parse().ok()?, month(mon)?, d.parse().ok()?, *time),
        _ => return None,
    };
    let (h, m, sec) = clock(time)?;
    if !(1..=31).contains(&day) {
        return None;
    }
    Some(days_from_civil(year, month, day) * 86_400 + h * 3600 + m * 60 + sec)
}

/// Days since 1970-01-01 of a proleptic Gregorian date (H. Hinnant's algorithm).
fn days_from_civil(y: i64, m: i64, d: i64) -> i64 {
    let y = if m <= 2 { y - 1 } else { y };
    let era = y.div_euclid(400);
    let yoe = y - era * 400;
    let doy = (153 * (if m > 2 { m - 3 } else { m + 9 }) + 2) / 5 + d - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}

#[cfg(test)]
mod tests {
    #[test]
    fn http_date() {
        assert_eq!(
            super::parse_http_date("Sun, 06 Nov 1994 08:49:37 GMT"),
            Some(784_111_777)
        );
        assert_eq!(
            super::parse_http_date("Thu, 01 Jan 1970 00:00:00 GMT"),
            Some(0)
        );
        assert_eq!(
            super::parse_http_date("Sunday, 06-Nov-94 08:49:37 GMT"),
            Some(784_111_777)
        );
        assert_eq!(
            super::parse_http_date("Sun Nov  6 08:49:37 1994"),
            Some(784_111_777)
        );
        assert_eq!(
            super::parse_http_date("Sun, 06 Nov 1994 25:49:37 GMT"),
            None
        );
        assert_eq!(
            super::parse_http_date("Sun, 06 Foo 1994 08:49:37 GMT"),
            None
        );
        assert_eq!(super::parse_http_date("soon"), None);
    }

    #[test]
    fn deadline_never_overflows() {
        let far = super::deadline(std::time::Duration::MAX);
        assert!(far > tokio::time::Instant::now());
    }
}
