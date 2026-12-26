package next

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestVerifyAndParseWebhook(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	secret := "whsec_" + base64.StdEncoding.EncodeToString(key)
	body := []byte(`{"id":"evt_test","type":"echo.created","echoCreated":{"echo":{"id":"echo_1","kind":"echo"}}}`)
	req, err := http.NewRequest(http.MethodPost, "/hook/next", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0).UTC()
	ts := strconv.FormatInt(now.Unix(), 10)
	sig, err := SignBody(secret, "evt_test", ts, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(headerID, "evt_test")
	req.Header.Set(headerTimestamp, ts)
	req.Header.Set(headerSignature, sig)

	if err := VerifyWebhook(secret, 300, req, body, now); err != nil {
		t.Fatal(err)
	}
	ev, err := ParseWebhook(body)
	if err != nil {
		t.Fatal(err)
	}
	if ev.EchoID != "echo_1" || ev.Topic != TopicCreated {
		t.Fatalf("parsed = %+v", ev)
	}
}

func TestVerifyRejectsBadSignature(t *testing.T) {
	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	body := []byte(`{"type":"echo.deleted","echoDeleted":{"id":"echo_1"}}`)
	req, _ := http.NewRequest(http.MethodPost, "/hook/next", nil)
	now := time.Now().UTC()
	req.Header.Set(headerID, "evt_test")
	req.Header.Set(headerTimestamp, strconv.FormatInt(now.Unix(), 10))
	req.Header.Set(headerSignature, "v1,deadbeef")
	if err := VerifyWebhook(secret, 300, req, body, now); err == nil {
		t.Fatal("expected invalid signature")
	}
}

func TestParseIgnoresArticleAndUnknownTopic(t *testing.T) {
	article := []byte(`{"type":"echo.updated","echoUpdated":{"echo":{"id":"echo_a","kind":"article"}}}`)
	ev, err := ParseWebhook(article)
	if err != nil {
		t.Fatal(err)
	}
	if ev.EchoID != "" {
		t.Fatalf("article should be ignored: %+v", ev)
	}
	other := []byte(`{"type":"comment.created"}`)
	ev, err = ParseWebhook(other)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Topic != "comment.created" || ev.EchoID != "" {
		t.Fatalf("parsed = %+v", ev)
	}
}
