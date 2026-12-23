package legacy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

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

	c := New(srv.URL, "token")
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
