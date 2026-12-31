package ui

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Nano is an amount of USD in nano-dollars (1e-9), the platform's money unit.
type Nano int64

const nanoPerUnit = 1_000_000_000

// ParseNano parses a decimal USD string with up to 9 decimals ("-1.5", "0.1289652").
func ParseNano(s string) (Nano, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, errors.New("empty amount")
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(frac) > 9 || !digits(whole) || (frac != "" && !digits(frac)) {
		return 0, fmt.Errorf("invalid amount %q", s)
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > math.MaxInt64/nanoPerUnit-1 {
		return 0, fmt.Errorf("amount out of range %q", s)
	}
	f := int64(0)
	if frac != "" {
		f, _ = strconv.ParseInt(frac+strings.Repeat("0", 9-len(frac)), 10, 64)
	}
	v := w*nanoPerUnit + f
	if neg {
		v = -v
	}
	return Nano(v), nil
}

func digits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// CeilTo4 rounds up (towards +inf) to a multiple of $0.0001 — the user-facing precision.
func (n Nano) CeilTo4() Nano {
	const step = 100_000
	if r := n % step; r != 0 {
		if n > 0 {
			return n - r + step
		}
		return n - r
	}
	return n
}

// USD formats with exactly 4 decimals: "$1.3955", "-$0.2000".
func (n Nano) USD() string {
	n = n.CeilTo4()
	sign := ""
	if n < 0 {
		sign = "-"
		n = -n
	}
	whole := int64(n) / nanoPerUnit
	frac := (int64(n) % nanoPerUnit) / 100_000
	return fmt.Sprintf("%s$%s.%04d", sign, groupThousands(whole), frac)
}

// ExactUSD formats a unit price without rounding: at least 4 and up to 9 decimals, trailing zeros
// past the 4th dropped ("$0.2790924", "$0.1290", "$0.000000125"). Unit prices are exact to the
// nano-dollar and only a charge is rounded (once, to $0.0001), so a price table shows them as is.
func (n Nano) ExactUSD() string {
	sign := ""
	v := int64(n)
	if v < 0 {
		sign = "-"
		v = -v
	}
	frac := strings.TrimRight(fmt.Sprintf("%09d", v%nanoPerUnit), "0")
	if len(frac) < 4 {
		frac += strings.Repeat("0", 4-len(frac))
	}
	return fmt.Sprintf("%s$%s.%s", sign, groupThousands(v/nanoPerUnit), frac)
}

// AlignDecimals right-pads amounts with spaces to the same number of decimals, so that a
// right-aligned column lines up on the decimal point.
func AlignDecimals(amounts []string) []string {
	most := 0
	for _, a := range amounts {
		if _, frac, ok := strings.Cut(a, "."); ok && len(frac) > most {
			most = len(frac)
		}
	}
	out := make([]string, len(amounts))
	for i, a := range amounts {
		pad := 0
		if _, frac, ok := strings.Cut(a, "."); ok {
			pad = most - len(frac)
		} else if most > 0 {
			pad = most + 1 // no decimal point ("—"): end where the integer part ends
		}
		out[i] = a + strings.Repeat(" ", pad)
	}
	return out
}

func groupThousands(v int64) string {
	s := strconv.FormatInt(v, 10)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// ParseLimit parses a spending limit a person typed ("0.5", "$2", "0.0100"): a plain USD amount
// with at most 7 integer digits and 4 decimals (the API's max_cost_estimate form). It returns the amount with
// exactly 4 decimals ("0.5000") and in nano-dollars.
func ParseLimit(s string) (string, Nano, error) {
	t := strings.TrimPrefix(strings.TrimSpace(s), "$")
	whole, frac, _ := strings.Cut(t, ".")
	if whole == "" || len(whole) > 7 || len(frac) > 4 || !digits(whole) || !digits(frac) || strings.HasSuffix(t, ".") {
		return "", 0, fmt.Errorf("%q is not a USD amount with at most 4 decimals, such as 0.5000", s)
	}
	n, err := ParseNano(t)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("%d.%04d", int64(n)/nanoPerUnit, (int64(n)%nanoPerUnit)/100_000), n, nil
}

// Money formats an API Money string ("48.6045") for display; unparsable input is shown as is.
func Money(s string) string {
	if s == "" {
		return "—"
	}
	n, err := ParseNano(s)
	if err != nil {
		return Sanitize(s)
	}
	return n.USD()
}

// MeterUnit names a price meter's unit for "$X / unit" ("per" is the quantity quoted).
func MeterUnit(meter string, per int64) string {
	unit := map[string]string{
		"token_in": "input tokens", "token_out": "output tokens", "token_cached_read": "cached input tokens",
		"token_cached_write": "cache-write tokens", "token_reasoning": "reasoning tokens",
		"token_image_in": "image input tokens", "token_image_out": "image output tokens",
		"token_audio_in": "audio input tokens", "token_audio_out": "audio output tokens",
		"token_cached_audio_in": "cached audio input tokens",
		"image":                 "image", "megapixel": "megapixel", "megapixel_second": "megapixel-second", "step": "step", "output_second": "second of output",
		"input_second": "second of input", "char": "characters", "audio_minute": "minute of audio", "request": "request",
	}[meter]
	if unit == "" {
		unit = meter
	}
	switch per {
	case 0, 1:
		return unit
	case 1_000_000:
		return "1M " + unit
	case 1_000:
		return "1K " + unit
	}
	return strconv.FormatInt(per, 10) + " " + unit
}

// StartedUnit words the unit of a price line that is charged by the started unit (the line's
// increment): every started second costs a whole one. "" = the unit as it is.
func StartedUnit(unit string, per int64, increment string) string {
	increment = Sanitize(strings.TrimSpace(increment))
	switch {
	case increment == "":
		return unit
	case increment == "1" && per <= 1:
		return "started " + unit
	}
	return unit + ", in started units of " + increment
}

// ShortUnit is the compact unit used in tables ("/s", "/img", "/1M in").
func ShortUnit(meter string, per int64) string {
	u := map[string]string{
		"token_in": "in", "token_out": "out", "token_cached_read": "cached", "token_cached_write": "cache write",
		"token_reasoning": "reasoning", "token_image_in": "image in", "token_image_out": "image out",
		"token_audio_in": "audio in", "token_audio_out": "audio out", "token_cached_audio_in": "cached audio in", "image": "img", "megapixel": "MP", "megapixel_second": "MP·s", "step": "step", "output_second": "s",
		"input_second": "s in", "char": "char", "audio_minute": "min", "request": "req",
	}[meter]
	if u == "" {
		u = meter
	}
	switch per {
	case 0, 1:
		return "/" + u
	case 1_000_000:
		return "/1M " + u
	case 1_000:
		return "/1K " + u
	}
	return "/" + strconv.FormatInt(per, 10) + " " + u
}

// Bytes formats a size with decimal units ("482 KB", "12.4 MB").
func Bytes(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	v := float64(n) / float64(div)
	suffix := []string{"KB", "MB", "GB", "TB"}[exp]
	if v >= 100 {
		return fmt.Sprintf("%.0f %s", v, suffix)
	}
	return fmt.Sprintf("%.1f %s", v, suffix)
}

// Clock formats an elapsed duration as m:ss or h:mm:ss.
func Clock(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	if s < 3600 {
		return fmt.Sprintf("%d:%02d", s/60, s%60)
	}
	return fmt.Sprintf("%d:%02d:%02d", s/3600, (s%3600)/60, s%60)
}

// Duration formats a duration compactly ("8s", "1m 08s", "2h 05m").
func Duration(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	default:
		return fmt.Sprintf("%dh %02dm", s/3600, (s%3600)/60)
	}
}

// Ago formats a Unix time relative to now ("just now", "5m ago", "3d ago"), falling back to a
// date for anything older than a week.
func Ago(unix int64, now time.Time) string {
	if unix <= 0 {
		return "—"
	}
	t := time.Unix(unix, 0)
	d := now.Sub(t)
	switch {
	case d < 0:
		return "in " + Duration(-d)
	case d < 45*time.Second:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
	return t.Local().Format("2006-01-02")
}

// Timestamp formats a Unix time in local time.
func Timestamp(unix int64) string {
	if unix <= 0 {
		return "—"
	}
	return time.Unix(unix, 0).Local().Format("2006-01-02 15:04:05 MST")
}
