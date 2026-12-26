package legacy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/sink"
)

func TestLegacySinkWriteAndUpload(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/files/upload", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("multipart: %v", err)
		}
		if _, _, err := r.FormFile("file"); err != nil {
			t.Errorf("file field: %v", err)
		}
		if got := r.FormValue("category"); got != "image" {
			t.Errorf("category = %q, want image", got)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 1, "data": map[string]string{"id": "legacy-file"}})
	})
	mux.HandleFunc("POST /api/echo", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var dto map[string]any
		if err := json.Unmarshal(body, &dto); err != nil {
			t.Errorf("json: %v", err)
		}
		if dto["private"] != true {
			t.Errorf("private = %v", dto["private"])
		}
		ext, _ := dto["extension"].(map[string]any)
		if ext["type"] != "MUSIC" {
			t.Errorf("extension = %v", dto["extension"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 1, "data": map[string]any{"id": "legacy-echo"}})
	})
	mux.HandleFunc("GET /api/file/legacy-file", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 1, "data": map[string]string{"id": "legacy-file", "category": "file"}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := New(srv.URL, "token").AsSink()
	ctx := context.Background()
	fileID, err := c.UploadFile(ctx, "a.png", "image/png", []byte("png"))
	if err != nil || fileID != "legacy-file" {
		t.Fatalf("file = %s err=%v", fileID, err)
	}
	ok, err := c.FileExists(ctx, fileID)
	if err != nil || !ok {
		t.Fatalf("exists = %v err=%v", ok, err)
	}
	match, err := c.FileMatches(ctx, fileID, "a.png", "image/png")
	if err != nil {
		t.Fatal(err)
	}
	if match {
		t.Fatal("file category should not match image")
	}
	created, err := c.CreateEcho(ctx, sink.WriteInput{
		Echo: model.Echo{
			Content:   "hi",
			Private:   true,
			CreatedAt: 10,
			Extension: &model.Extension{Type: "MUSIC", Payload: map[string]any{"url": "https://m.example"}},
		},
		TagIDs:        []string{"daily"},
		TargetFileIDs: []string{fileID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "legacy-echo" {
		t.Fatalf("created = %+v", created)
	}
}

func TestLegacyUploadCategory(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		want        string
	}{
		{"a.png", "image/png", "image"},
		{"jinvic.jpg", "image/jpeg", "image"},
		{"clip.mp4", "video/mp4", "video"},
		{"a.mp3", "audio/mpeg", "audio"},
		{"note.pdf", "application/pdf", "pdf"},
		{"readme.md", "text/markdown", "markdown"},
		{"jinvic.jpg", "", "image"},
		{"blob.bin", "application/octet-stream", "file"},
	}
	for _, tc := range cases {
		if got := legacyUploadCategory(tc.name, tc.contentType); got != tc.want {
			t.Fatalf("legacyUploadCategory(%q, %q) = %q, want %q", tc.name, tc.contentType, got, tc.want)
		}
	}
}
