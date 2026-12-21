package vber

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// SignatureHeader is the webhook signature header.
const SignatureHeader = "X-Vber-Signature"

// VerifyOptions tunes VerifyWebhook.
type VerifyOptions struct {
	// Tolerance is the maximum age of the signature timestamp (default 5 minutes; negative disables).
	Tolerance time.Duration
	// Now overrides the clock (tests).
	Now time.Time
}

// VerifyWebhook checks X-Vber-Signature (t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + body)>,
// one v1 per active secret during a rotation) over the RAW body and decodes the event. Pass the
// body exactly as received. Deliveries are at-least-once: de-duplicate on X-Event-Id (= event ID).
func VerifyWebhook(payload []byte, signature string, secrets []string, opts VerifyOptions) (*WebhookEvent, error) {
	var keys []string
	for _, s := range secrets {
		if s != "" {
			keys = append(keys, s)
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: no webhook secret (WithWebhookSecret or VBER_WEBHOOK_SECRET)", ErrWebhookVerification)
	}
	if signature == "" {
		return nil, fmt.Errorf("%w: missing %s header", ErrWebhookVerification, SignatureHeader)
	}
	var ts string
	var candidates []string
	for _, part := range strings.Split(signature, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			if v != "" {
				candidates = append(candidates, strings.ToLower(v))
			}
		}
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(candidates) == 0 {
		return nil, fmt.Errorf("%w: malformed signature header", ErrWebhookVerification)
	}
	tolerance := opts.Tolerance
	if tolerance == 0 {
		tolerance = 5 * time.Minute
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if tolerance > 0 {
		if d := now.Sub(time.Unix(sec, 0)); d > tolerance || d < -tolerance {
			return nil, fmt.Errorf("%w: signature timestamp is outside the tolerance (replayed or clock skew)", ErrWebhookVerification)
		}
	}
	ok := false
	for _, key := range keys {
		m := hmac.New(sha256.New, []byte(key))
		m.Write([]byte(ts + "."))
		m.Write(payload)
		want := []byte(hex.EncodeToString(m.Sum(nil)))
		for _, c := range candidates {
			if hmac.Equal([]byte(c), want) {
				ok = true
			}
		}
	}
	if !ok {
		return nil, fmt.Errorf("%w: signature does not match", ErrWebhookVerification)
	}
	var ev WebhookEvent
	if err := json.Unmarshal(payload, &ev); err != nil {
		return nil, fmt.Errorf("%w: the signed body is not JSON", ErrWebhookVerification)
	}
	return &ev, nil
}

// SignWebhook returns a signature header for payload — for tests of your own webhook handler.
func SignWebhook(payload []byte, secret string, at time.Time) string {
	ts := strconv.FormatInt(at.Unix(), 10)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "."))
	m.Write(payload)
	return "t=" + ts + ",v1=" + hex.EncodeToString(m.Sum(nil))
}

// WebhooksService is the verifier bound to the client's webhook secret(s).
type WebhooksService struct{ secrets []string }

// Verify checks a delivery with the client's secret(s).
func (s *WebhooksService) Verify(payload []byte, signature string, opts VerifyOptions) (*WebhookEvent, error) {
	return VerifyWebhook(payload, signature, s.secrets, opts)
}

// VerifyRequest reads the signature header of an incoming request; payload is its raw body.
func (s *WebhooksService) VerifyRequest(payload []byte, h http.Header, opts VerifyOptions) (*WebhookEvent, error) {
	return VerifyWebhook(payload, strings.Join(h.Values(SignatureHeader), ","), s.secrets, opts)
}
