package next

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

func TestNextClientCreateAndUpload(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/tags", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "tag_abc", "label": "daily"})
	})
	mux.HandleFunc("GET /files/storages", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"default": "s3-main",
			"storages": []map[string]any{
				{"id": "local", "type": "local", "enabled": true, "ready": true},
				{"id": "s3-main", "type": "s3", "enabled": true, "ready": true},
			},
		})
	})
	mux.HandleFunc("POST /files/upload", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("multipart: %v", err)
		}
		if got := r.FormValue("storage"); got != "s3-main" {
			t.Errorf("storage = %q, want s3-main", got)
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"files": []map[string]string{{"id": "file_abc"}}})
	})
	mux.HandleFunc("POST /api/v1/echoes", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var dto map[string]any
		if err := json.Unmarshal(body, &dto); err != nil {
			t.Errorf("json: %v", err)
		}
		if dto["kind"] != "echo" {
			t.Errorf("kind = %v", dto["kind"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "echo_abc", "version": "1"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := New(srv.URL, "token")
	ctx := context.Background()
	tagID, err := c.EnsureTag(ctx, "daily")
	if err != nil || tagID != "tag_abc" {
		t.Fatalf("tag = %s err=%v", tagID, err)
	}
	fileID, err := c.UploadFile(ctx, "a.png", "image/png", []byte("png"))
	if err != nil || fileID != "file_abc" {
		t.Fatalf("file = %s err=%v", fileID, err)
	}
	created, err := c.CreateEcho(ctx, sink.WriteInput{
		Echo:          model.Echo{Content: "hi", CreatedAt: 10},
		TagIDs:        []string{tagID},
		TargetFileIDs: []string{fileID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "echo_abc" || created.Version != 1 {
		t.Fatalf("created = %+v", created)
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

func TestPickUploadStorage(t *testing.T) {
	got := pickUploadStorage(storageListResponse{
		Default: "missing",
		Storages: []storageMount{
			{ID: "cold", Type: "s3", Enabled: true, Ready: false},
			{ID: "disk", Type: "local", Enabled: true, Ready: true},
			{ID: "s3-main", Type: "s3", Enabled: true, Ready: true},
		},
	})
	if got != "disk" {
		t.Fatalf("storage = %q, want disk", got)
	}
}

func TestNextClientUpdateOmitsKind(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("PATCH /api/v1/echoes/echo_abc", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("updateMask"); got != echoUpdateMask {
			t.Errorf("updateMask = %q, want %q", got, echoUpdateMask)
		}
		body, _ := io.ReadAll(r.Body)
		var dto map[string]any
		if err := json.Unmarshal(body, &dto); err != nil {
			t.Errorf("json: %v", err)
		}
		if _, ok := dto["kind"]; ok {
			t.Errorf("kind should be omitted, got %v", dto["kind"])
		}
		if dto["version"] != "2" && dto["version"] != float64(2) {
			t.Errorf("version = %v", dto["version"])
		}
		ext, _ := dto["extension"].(map[string]any)
		if ext["type"] != "music" {
			t.Errorf("extension = %v", dto["extension"])
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "echo_abc", "version": "3"})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	updated, err := New(srv.URL, "token").UpdateEcho(context.Background(), "echo_abc", 2, sink.WriteInput{
		Echo: model.Echo{
			Content: "updated",
			Extension: &model.Extension{
				Type:          "music",
				SchemaVersion: 1,
				Payload:       map[string]any{"url": "https://m.example"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != "echo_abc" || updated.Version != 3 {
		t.Fatalf("updated = %+v", updated)
	}
}
