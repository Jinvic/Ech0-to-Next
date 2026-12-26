package next

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/source"
)

func TestNextGetAndDownload(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/echoes/echo_abc", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":         "echo_abc",
			"kind":       "echo",
			"status":     "published",
			"content":    "hello",
			"layout":     "waterfall",
			"visibility": "protected",
			"createTime": "2026-01-02T03:04:05Z",
			"tags":       []map[string]string{{"id": "tag_1", "label": "daily"}},
			"attachments": []map[string]any{
				{"position": 1, "file": map[string]any{"id": "file_b", "label": "b.png", "mimeType": "image/png", "sizeBytes": "2048"}},
				{"position": 0, "file": map[string]any{"id": "file_a", "label": "a.png", "mimeType": "image/png", "sizeBytes": 1024}},
			},
			"extension": map[string]any{"type": "music", "schemaVersion": 1, "payload": map[string]any{"url": "https://m.example"}},
		})
	})
	mux.HandleFunc("GET /api/v1/echoes/echo_article", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "echo_article", "kind": "article", "status": "published"})
	})
	mux.HandleFunc("GET /api/v1/echoes/missing", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("GET /api/v1/files/file_a", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "file_a", "label": "a.png", "mimeType": "image/png", "sizeBytes": "1024",
		})
	})
	mux.HandleFunc("GET /files/file_a/content", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png-bytes"))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := New(srv.URL, "token").AsSource()
	echo, err := c.GetEcho(context.Background(), "echo_abc")
	if err != nil {
		t.Fatal(err)
	}
	if !echo.Private || echo.Extension == nil || echo.Extension.Type != "MUSIC" {
		t.Fatalf("echo = %+v", echo)
	}
	if echo.CreatedAt != 1767323045 {
		t.Fatalf("created_at = %d", echo.CreatedAt)
	}
	if len(echo.Attachments) != 2 || echo.Attachments[0].SourceFileID != "file_a" {
		t.Fatalf("attachments = %+v", echo.Attachments)
	}
	if echo.Attachments[0].Size != 1024 || echo.Attachments[1].Size != 2048 {
		t.Fatalf("attachment sizes = %+v", echo.Attachments)
	}
	if _, err := c.GetEcho(context.Background(), "echo_article"); err != source.ErrSkip {
		t.Fatalf("article err = %v", err)
	}
	if _, err := c.GetEcho(context.Background(), "missing"); err != source.ErrNotFound {
		t.Fatalf("missing err = %v", err)
	}
	name, ct, data, err := c.DownloadFile(context.Background(), model.Attachment{SourceFileID: "file_a", Name: "a.png", ContentType: "image/png"})
	if err != nil {
		t.Fatal(err)
	}
	if name != "a.png" || ct != "image/png" || string(data) != "png-bytes" {
		t.Fatalf("download %s %s %s", name, ct, data)
	}
	name, ct, data, err = c.DownloadFile(context.Background(), model.Attachment{SourceFileID: "file_a"})
	if err != nil {
		t.Fatal(err)
	}
	if name != "a.png" || ct != "image/png" || string(data) != "png-bytes" {
		t.Fatalf("download from metadata %s %s %s", name, ct, data)
	}
}

func TestNextClientVersion(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/instance", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"releaseVersion": "1.0.0-rc.1"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	got, err := New(srv.URL, "").Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got != "1.0.0-rc.1" {
		t.Fatalf("version = %q", got)
	}
}

func TestNextClientSession(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/auth/session", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session": map[string]any{
				"scopes":   []string{"echo:read", "echo:write", "file:read", "file:write"},
				"audience": "api",
				"user":     map[string]string{"username": "neo"},
			},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	got, err := New(srv.URL, "token").Session(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Username != "neo" || got.Audience != "api" || len(got.Scopes) != 4 {
		t.Fatalf("session = %+v", got)
	}

	if _, err := New(srv.URL, "bad").Session(context.Background()); err == nil {
		t.Fatal("expected invalid token")
	}
}
