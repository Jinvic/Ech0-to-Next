package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/source/legacy"
	nextsrc "github.com/Jinvic/ech0-to-next/internal/source/next"
	"github.com/Jinvic/ech0-to-next/internal/store"
)

func TestLegacyHookEnqueuesEcho(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.EnsureStarted(context.Background(), store.DirectionLegacyToNext, time.Unix(100, 0).UTC()); err != nil {
		t.Fatal(err)
	}

	secret := "hook-secret"
	now := time.Unix(1_700_000_100, 0).UTC()
	srv := &Server{Store: st, Direction: store.DirectionLegacyToNext, WebhookSecret: secret, MaxSkew: 300, Now: func() time.Time { return now }}
	body := []byte(`{"topic":"echo.updated","payload_raw":{"Echo":{"id":"src-9"}}}`)
	req := httptest.NewRequest(http.MethodPost, "/hook/legacy", bytes.NewReader(body))
	req.Header.Set("X-Ech0-Timestamp", strconv.FormatInt(now.Unix(), 10))
	req.Header.Set("X-Ech0-Event", "echo.updated")
	req.Header.Set("X-Ech0-Signature", legacy.SignBody(secret, body))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	job, err := st.ClaimJob(req.Context())
	if err != nil || job == nil {
		t.Fatalf("job = %+v err=%v", job, err)
	}
	if job.Kind != store.JobUpsert || job.OriginEchoID != "src-9" {
		t.Fatalf("job = %+v", job)
	}
}

func TestLegacyHookDebugLogsRequest(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.EnsureStarted(context.Background(), store.DirectionLegacyToNext, time.Unix(100, 0).UTC()); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	secret := "hook-secret"
	now := time.Unix(1_700_000_100, 0).UTC()
	srv := &Server{
		Store:         st,
		Direction:     store.DirectionLegacyToNext,
		WebhookSecret: secret,
		MaxSkew:       300,
		Now:           func() time.Time { return now },
		Log:           slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	body := []byte(`{"topic":"echo.updated","payload_raw":{"Echo":{"id":"src-9","content":"hello"}}}`)
	req := httptest.NewRequest(http.MethodPost, "/hook/legacy", bytes.NewReader(body))
	req.Header.Set("X-Ech0-Timestamp", strconv.FormatInt(now.Unix(), 10))
	req.Header.Set("X-Ech0-Event", "echo.updated")
	req.Header.Set("X-Ech0-Signature", legacy.SignBody(secret, body))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	got := buf.String()
	for _, want := range []string{"webhook request", "/hook/legacy", "echo.updated", "hello", "X-Ech0-Signature"} {
		if !strings.Contains(got, want) {
			t.Fatalf("log missing %q:\n%s", want, got)
		}
	}
}

func TestLegacyHookRejectsBadSignature(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := &Server{Store: st, WebhookSecret: "secret", MaxSkew: 300}
	req := httptest.NewRequest(http.MethodPost, "/hook/legacy", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestNextHookEnqueuesEcho(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.EnsureStarted(context.Background(), store.DirectionNextToLegacy, time.Unix(100, 0).UTC()); err != nil {
		t.Fatal(err)
	}

	secret := "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
	now := time.Unix(1_700_000_100, 0).UTC()
	srv := &Server{Store: st, Direction: store.DirectionNextToLegacy, WebhookSecret: secret, MaxSkew: 300, Now: func() time.Time { return now }}
	body := []byte(`{"type":"echo.updated","echoUpdated":{"echo":{"id":"echo_9","kind":"echo"}}}`)
	req := httptest.NewRequest(http.MethodPost, "/hook/next", bytes.NewReader(body))
	ts := strconv.FormatInt(now.Unix(), 10)
	sig, err := nextsrc.SignBody(secret, "evt_9", ts, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("webhook-id", "evt_9")
	req.Header.Set("webhook-timestamp", ts)
	req.Header.Set("webhook-signature", sig)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	job, err := st.ClaimJob(req.Context())
	if err != nil || job == nil {
		t.Fatalf("job = %+v err=%v", job, err)
	}
	if job.Kind != store.JobUpsert || job.OriginEchoID != "echo_9" {
		t.Fatalf("job = %+v", job)
	}

	legacyReq := httptest.NewRequest(http.MethodPost, "/hook/legacy", bytes.NewReader(body))
	legacyRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(legacyRec, legacyReq)
	if legacyRec.Code != http.StatusNotFound {
		t.Fatalf("legacy hook status = %d", legacyRec.Code)
	}
}
