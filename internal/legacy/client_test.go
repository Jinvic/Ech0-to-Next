package legacy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/source"
)

func TestLegacyGetAndDownload(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/echo/src-1", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 1,
			"data": map[string]any{
				"id":         "src-1",
				"content":    "hello",
				"private":    true,
				"created_at": 123,
				"tags":       []map[string]string{{"name": "daily"}},
				"echo_files": []map[string]any{
					{
						"file_id":    "file-b",
						"sort_order": 1,
						"file":       map[string]any{"id": "file-b", "name": "b.png", "content_type": "image/png"},
					},
					{
						"file_id":    "file-a",
						"sort_order": 0,
						"file":       map[string]any{"id": "file-a", "name": "a.png", "content_type": "image/png"},
					},
				},
				"extension": map[string]any{"type": "MUSIC", "payload": map[string]any{"url": "https://m.example"}},
			},
		})
	})
	mux.HandleFunc("GET /api/echo/missing", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "msg": "找不到Echo"})
	})
	mux.HandleFunc("GET /api/file/file-a/stream", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png-bytes"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := New(srv.URL, "token").AsSource()
	echo, err := c.GetEcho(context.Background(), "src-1")
	if err != nil {
		t.Fatal(err)
	}
	if !echo.Private || echo.Extension == nil || echo.Extension.Type != "music" {
		t.Fatalf("echo = %+v", echo)
	}
	if len(echo.Attachments) != 2 || echo.Attachments[0].SourceFileID != "file-a" || echo.Attachments[1].SourceFileID != "file-b" {
		t.Fatalf("attachments = %+v", echo.Attachments)
	}
	if _, err := c.GetEcho(context.Background(), "missing"); err != source.ErrNotFound {
		t.Fatalf("missing err = %v", err)
	}
	name, ct, data, err := c.DownloadFile(context.Background(), model.Attachment{SourceFileID: "file-a", Name: "a.png"})
	if err != nil {
		t.Fatal(err)
	}
	if name != "a.png" || ct != "image/png" || string(data) != "png-bytes" {
		t.Fatalf("download %s %s %s", name, ct, data)
	}
}

func TestLegacyInspectToken(t *testing.T) {
	token := testJWT(t, map[string]any{
		"username": "Jinvic",
		"typ":      "access",
		"scope":    []string{"echo:read", "echo:private", "file:read"},
		"exp":      time.Now().Add(time.Hour).Unix(),
	})
	got, err := New("http://example.invalid", token).InspectToken()
	if err != nil {
		t.Fatal(err)
	}
	if got.Username != "Jinvic" || len(got.Scopes) != 3 {
		t.Fatalf("token = %+v", got)
	}

	expired := testJWT(t, map[string]any{
		"typ":   "access",
		"scope": []string{"echo:read", "echo:private", "file:read"},
		"exp":   time.Now().Add(-time.Hour).Unix(),
	})
	if _, err := New("http://example.invalid", expired).InspectToken(); err == nil {
		t.Fatal("expected expired token")
	}
	if _, err := New("http://example.invalid", "not-a-jwt").InspectToken(); err == nil {
		t.Fatal("expected non-jwt token")
	}
}

func TestLegacyVersion(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/hello", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 1,
			"data": map[string]any{"version": "6.0.1"},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	got, err := New(srv.URL, "").Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "6.0.1" {
		t.Fatalf("version = %q", got)
	}
}

func TestLegacyProbeAuth(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/files", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 1, "data": map[string]any{}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	if err := New(srv.URL, "good").ProbeAuth(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := New(srv.URL, "bad").ProbeAuth(context.Background()); err == nil {
		t.Fatal("expected probe failure")
	}
}

func testJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	return "hdr." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}
