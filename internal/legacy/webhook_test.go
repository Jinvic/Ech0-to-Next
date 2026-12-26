package legacy

import (
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestVerifyAndParseWebhook(t *testing.T) {
	secret := "s3cret"
	body := []byte(`{"topic":"echo.created","event_name":"EchoCreated","payload_raw":{"Echo":{"id":"echo-1","content":"hi","private":true}},"occurred_at":1}`)
	req, err := http.NewRequest(http.MethodPost, "/hook/legacy", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	req.Header.Set(headerTimestamp, strconv.FormatInt(now.Unix(), 10))
	req.Header.Set(headerEvent, "echo.created")
	req.Header.Set(headerSignature, SignBody(secret, body))

	if err := VerifyWebhook(secret, 300, req, body, now); err != nil {
		t.Fatal(err)
	}
	ev, err := ParseWebhook(req, body)
	if err != nil {
		t.Fatal(err)
	}
	if ev.EchoID != "echo-1" || ev.Topic != TopicCreated {
		t.Fatalf("parsed = %+v", ev)
	}
}

func TestVerifyRejectsBadSignature(t *testing.T) {
	body := []byte(`{"topic":"echo.deleted","payload_raw":{"Echo":{"id":"echo-1"}}}`)
	req, _ := http.NewRequest(http.MethodPost, "/hook/legacy", nil)
	now := time.Now().UTC()
	req.Header.Set(headerTimestamp, strconv.FormatInt(now.Unix(), 10))
	req.Header.Set(headerSignature, "sha256=deadbeef")
	if err := VerifyWebhook("secret", 300, req, body, now); err == nil {
		t.Fatal("expected invalid signature")
	}
}

func TestParseIgnoresUnknownTopicWithoutEcho(t *testing.T) {
	body := []byte(`{"topic":"user.created","payload_raw":{}}`)
	ev, err := ParseWebhook(nil, body)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Topic != "user.created" || ev.EchoID != "" {
		t.Fatalf("parsed = %+v", ev)
	}
}
