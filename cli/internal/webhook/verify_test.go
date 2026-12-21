package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"testing"
	"time"
)

func TestVerify(t *testing.T) {
	secret := "whsec_test_secret"
	body := []byte(`{"id":"evt_1","object":"event","type":"task.succeeded"}`)
	at := time.Unix(1_797_000_000, 0)

	// Independent vector: HMAC-SHA256(secret, "<t>.<body>") as the webhook guide specifies.
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strconv.FormatInt(at.Unix(), 10) + "." + string(body)))
	want := "t=1797000000,v1=" + hex.EncodeToString(m.Sum(nil))
	if got := Header(secret, at, body); got != want {
		t.Fatalf("header %s, want %s", got, want)
	}

	if _, err := Verify(secret, want, body, 5*time.Minute, at.Add(30*time.Second)); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	// Rotation: an old secret's v1 first, the current one second.
	rotated := Header("whsec_old", at, body) + ",v1=" + hex.EncodeToString(Sign(secret, "1797000000", body))
	if _, err := Verify(secret, rotated, body, 5*time.Minute, at); err != nil {
		t.Fatalf("rotation header rejected: %v", err)
	}
	cases := []struct {
		name   string
		header string
		body   []byte
		now    time.Time
		want   error
	}{
		{"tampered body", want, []byte(`{"id":"evt_2"}`), at, ErrMismatch},
		{"wrong secret", Header("other", at, body), body, at, ErrMismatch},
		{"stale", want, body, at.Add(6 * time.Minute), ErrStale},
		{"future", want, body, at.Add(-6 * time.Minute), ErrStale},
		{"no v1", "t=1797000000", body, at, ErrMalformed},
		{"no t", "v1=" + hex.EncodeToString(Sign(secret, "1", body)), body, at, ErrMalformed},
		{"bad hex", "t=1797000000,v1=zz", body, at, ErrMalformed},
		{"short mac", "t=1797000000,v1=abcd", body, at, ErrMalformed},
		{"garbage", "nonsense", body, at, ErrMalformed},
	}
	for _, c := range cases {
		if _, err := Verify(secret, c.header, c.body, 5*time.Minute, c.now); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
	}
}
