package httputil

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHeaderMapRedactsSecrets(t *testing.T) {
	h := make(http.Header)
	h.Set("Authorization", "Bearer secret-token")
	h.Set("X-Ech0-Signature", "sha256=abc")
	got := HeaderMap(h)
	if got["Authorization"] != redacted {
		t.Fatalf("authorization = %q", got["Authorization"])
	}
	if got["X-Ech0-Signature"] != "sha256=abc" {
		t.Fatalf("signature = %q", got["X-Ech0-Signature"])
	}
}

func TestBodyForLogOmitsBinary(t *testing.T) {
	if got := BodyForLog("application/json", []byte(`{"ok":true}`)); got != `{"ok":true}` {
		t.Fatalf("json body = %q", got)
	}
	if got := BodyForLog("multipart/form-data; boundary=abc", []byte("binary-bytes")); got != "<12 bytes>" {
		t.Fatalf("multipart body = %q", got)
	}
}

func TestClientDebugLogsOutgoingRequest(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"content":"hi"}` {
			t.Errorf("server body = %s", body)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := New(srv.URL, "secret-token")
	c.Log = log
	resp, err := c.Do(context.Background(), http.MethodPatch, "/api/v1/echoes/echo_abc?updateMask=extension", JSONBody([]byte(`{"content":"hi"}`)), "application/json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	got := buf.String()
	for _, want := range []string{
		"api request",
		"PATCH",
		"/api/v1/echoes/echo_abc?updateMask=extension",
		`content`,
		redacted,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("log missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "secret-token") {
		t.Fatalf("token leaked in log:\n%s", got)
	}
}
