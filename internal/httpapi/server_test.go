package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/source/legacy"
	"github.com/Jinvic/ech0-to-next/internal/store"
)

func TestLegacyHookEnqueuesEcho(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	secret := "hook-secret"
	now := time.Unix(1_700_000_100, 0).UTC()
	srv := &Server{Store: st, WebhookSecret: secret, MaxSkew: 300, Now: func() time.Time { return now }}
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
	if job.Kind != store.JobUpsert || job.SourceEchoID != "src-9" {
		t.Fatalf("job = %+v", job)
	}
}

func TestLegacyHookDebugLogsRequest(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var buf bytes.Buffer
	secret := "hook-secret"
	now := time.Unix(1_700_000_100, 0).UTC()
	srv := &Server{
		Store:         st,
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
