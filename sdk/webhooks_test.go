package vber_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	vber "go.vber.ai/sdk"
)

type vector struct {
	Secret            string `json:"secret"`
	RetiredSecret     string `json:"retired_secret"`
	Timestamp         int64  `json:"timestamp"`
	EventID           string `json:"event_id"`
	Body              string `json:"body"`
	Signature         string `json:"signature"`
	SignatureRotating string `json:"signature_rotating"`
	SignatureTampered string `json:"signature_tampered"`
}

func loadVector(t *testing.T) vector {
	t.Helper()
	b, err := os.ReadFile(sharedFile(t, "fixtures", "webhook.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v vector
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestWebhookVector(t *testing.T) {
	needFixtures(t)
	v := loadVector(t)
	at := vber.VerifyOptions{Now: time.Unix(v.Timestamp, 0)}
	ev, err := vber.VerifyWebhook([]byte(v.Body), v.Signature, []string{v.Secret}, at)
	if err != nil || ev.ID != v.EventID || ev.Type != "task.succeeded" {
		t.Fatalf("%+v %v", ev, err)
	}
	if task, err := ev.Task(); err != nil || task.ID == "" || task.Status != vber.TaskSucceeded {
		t.Fatalf("task %v %v", task, err)
	}
	for _, sec := range []string{v.Secret, v.RetiredSecret} {
		if _, err := vber.VerifyWebhook([]byte(v.Body), v.SignatureRotating, []string{sec}, at); err != nil {
			t.Fatalf("rotation %v", err)
		}
	}
	if _, err := vber.VerifyWebhook([]byte(v.Body), v.Signature, []string{"whsec_other", v.Secret}, at); err != nil {
		t.Fatal(err)
	}
	bad := []struct{ body, sig, secret string }{
		{v.Body, v.SignatureTampered, v.Secret},
		{v.Body + " ", v.Signature, v.Secret},
		{v.Body, v.Signature, "whsec_wrong"},
		{v.Body, "", v.Secret},
		{v.Body, "v1=abc", v.Secret},
		{v.Body, v.Signature, ""},
	}
	for _, b := range bad {
		if _, err := vber.VerifyWebhook([]byte(b.body), b.sig, []string{b.secret}, at); !errors.Is(err, vber.ErrWebhookVerification) {
			t.Fatalf("accepted %q: %v", b.sig, err)
		}
	}
	if _, err := vber.VerifyWebhook([]byte(v.Body), v.Signature, []string{v.Secret}, vber.VerifyOptions{Now: time.Unix(v.Timestamp+301, 0)}); err == nil || !strings.Contains(err.Error(), "tolerance") {
		t.Fatalf("stale accepted: %v", err)
	}
	if _, err := vber.VerifyWebhook([]byte(v.Body), v.Signature, []string{v.Secret}, vber.VerifyOptions{Tolerance: -1}); err != nil {
		t.Fatal(err)
	}
	if got := vber.SignWebhook([]byte(v.Body), v.Secret, time.Unix(v.Timestamp, 0)); got != v.Signature {
		t.Fatalf("sign %s", got)
	}
	c, _ := vber.NewClient(vber.WithAnonymous(), vber.WithWebhookSecret(v.Secret))
	h := http.Header{}
	h.Set("X-Vber-Signature", v.Signature)
	if _, err := c.Webhooks.VerifyRequest([]byte(v.Body), h, at); err != nil {
		t.Fatal(err)
	}
}

func TestMoney(t *testing.T) {
	for in, want := range map[string]int64{"1.3955": 1_395_500_000, "0.1289652": 128_965_200, "-4.2310": -4_231_000_000, "7": 7_000_000_000} {
		if got, err := vber.ToNanoUSD(in); err != nil || got != want {
			t.Fatalf("%s: %d %v", in, got, err)
		}
	}
	for _, bad := range []string{"1e3", "0.1234567891", "", "99999999999999"} {
		if _, err := vber.ToNanoUSD(bad); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
	for nano, want := range map[int64]string{1_395_500_000: "1.3955", 1_395_400_001: "1.3955", 0: "0.0000", -4_231_000_000: "-4.2310"} {
		if got := vber.FormatUSD(nano); got != want {
			t.Fatalf("%d: %s", nano, got)
		}
	}
}

func TestSSEReaderEdges(t *testing.T) {
	r := vber.NewSSEReader(strings.NewReader(": keep-alive\r\nevent: message_start\r\ndata: {\"a\":1}\r\n\r\ndata: line1\ndata: line2\n\ndata: tail"))
	var got [][2]string
	for {
		ev, err := r.Next()
		if err != nil {
			break
		}
		got = append(got, [2]string{ev.Event, ev.Data})
	}
	want := [][2]string{{"message_start", `{"a":1}`}, {"", "line1\nline2"}, {"", "tail"}}
	if len(got) != len(want) {
		t.Fatalf("%q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%q", got)
		}
	}
}
