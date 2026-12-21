// Package webhook verifies webhook signatures exactly like a receiver should (see the webhook guide):
// header "t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + raw body)>[,v1=…]" — several v1 values
// are present while a secret is being rotated; any one matching is enough.
package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Verification errors.
var (
	ErrMalformed = errors.New("malformed signature header")
	ErrStale     = errors.New("signature timestamp is outside the tolerance (possible replay)")
	ErrMismatch  = errors.New("no signature matches this secret and payload")
)

// Result describes a successful verification.
type Result struct {
	Timestamp time.Time
	Age       time.Duration
}

// Verify checks header against secret and body. tolerance bounds |now - t|.
func Verify(secret, header string, body []byte, tolerance time.Duration, now time.Time) (*Result, error) {
	var ts string
	var sigs [][]byte
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return nil, ErrMalformed
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			b, err := hex.DecodeString(v)
			if err != nil || len(b) != sha256.Size {
				return nil, ErrMalformed
			}
			sigs = append(sigs, b)
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 {
		return nil, ErrMalformed
	}
	signed := time.Unix(sec, 0)
	age := now.Sub(signed)
	if age > tolerance || age < -tolerance {
		return nil, ErrStale
	}
	want := Sign(secret, ts, body)
	for _, s := range sigs {
		if hmac.Equal(s, want) {
			return &Result{Timestamp: signed, Age: age}, nil
		}
	}
	return nil, ErrMismatch
}

// Sign computes one v1 MAC.
func Sign(secret, ts string, body []byte) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(ts))
	h.Write([]byte{'.'})
	h.Write(body)
	return h.Sum(nil)
}

// Header builds a signature header (used by tests and by `webhooks sign`-style tooling).
func Header(secret string, at time.Time, body []byte) string {
	ts := strconv.FormatInt(at.Unix(), 10)
	return "t=" + ts + ",v1=" + hex.EncodeToString(Sign(secret, ts, body))
}
