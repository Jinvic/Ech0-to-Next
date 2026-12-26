package legacy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strings"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/sink"
)

type Sink struct {
	*Client
}

type echoDTO struct {
	ID        string        `json:"id,omitempty"`
	Content   string        `json:"content"`
	EchoFiles []echoFileDTO `json:"echo_files,omitempty"`
	Layout    string        `json:"layout,omitempty"`
	Private   bool          `json:"private"`
	Extension *extensionDTO `json:"extension,omitempty"`
	Tags      []tagDTO      `json:"tags,omitempty"`
	CreatedAt *int64        `json:"created_at,omitempty"`
}

type echoFileDTO struct {
	FileID    string `json:"file_id"`
	SortOrder int    `json:"sort_order"`
}

type tagDTO struct {
	Name string `json:"name"`
}

type extensionDTO struct {
	Type    string         `json:"type"`
	Payload map[string]any `json:"payload"`
}

func (s *Sink) GetEcho(ctx context.Context, id string) (*sink.TargetEcho, error) {
	got, _, err := s.getEcho(ctx, id)
	if err != nil {
		if errors.Is(err, errNotFound) {
			return nil, sink.ErrNotFound
		}
		return nil, err
	}
	return &sink.TargetEcho{ID: got.ID, Version: 0}, nil
}

func (s *Sink) CreateEcho(ctx context.Context, in sink.WriteInput) (*sink.TargetEcho, error) {
	return s.writeEcho(ctx, http.MethodPost, toDTO("", in))
}

func (s *Sink) UpdateEcho(ctx context.Context, id string, _ int64, in sink.WriteInput) (*sink.TargetEcho, error) {
	return s.writeEcho(ctx, http.MethodPut, toDTO(id, in))
}

func (s *Sink) writeEcho(ctx context.Context, method string, dto echoDTO) (*sink.TargetEcho, error) {
	raw, err := json.Marshal(dto)
	if err != nil {
		return nil, err
	}
	resp, err := s.http.Do(ctx, method, "/api/echo", httputil.JSONBody(raw), "application/json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 8<<20)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, sink.ErrNotFound
	}
	var env resultEnvelope[echoDTO]
	if err := json.Unmarshal(body, &env); err != nil {
		if resp.StatusCode >= 300 {
			return nil, httputil.StatusFromResponse(resp, body)
		}
		return nil, fmt.Errorf("decode legacy write: %w", err)
	}
	if env.Code != 1 {
		if looksNotFound(env.Message) {
			return nil, sink.ErrNotFound
		}
		if resp.StatusCode >= 300 {
			return nil, httputil.StatusFromResponse(resp, body)
		}
		return nil, fmt.Errorf("legacy write echo: %s", env.Message)
	}
	if env.Data.ID == "" {
		return nil, fmt.Errorf("legacy write returned empty id")
	}
	return &sink.TargetEcho{ID: env.Data.ID, Version: 0}, nil
}

func (s *Sink) DeleteEcho(ctx context.Context, id string) error {
	resp, err := s.http.Do(ctx, http.MethodDelete, "/api/echo/"+id, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 1<<20)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil
	}
	var env resultEnvelope[any]
	if err := json.Unmarshal(body, &env); err == nil && env.Code != 1 && looksNotFound(env.Message) {
		return nil
	}
	if resp.StatusCode >= 300 {
		return httputil.StatusFromResponse(resp, body)
	}
	if env.Code != 1 && env.Message != "" {
		return fmt.Errorf("legacy delete echo: %s", env.Message)
	}
	return nil
}

func (s *Sink) EnsureTag(_ context.Context, label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", fmt.Errorf("tag label is required")
	}
	return label, nil
}

func (s *Sink) UploadFile(ctx context.Context, name, contentType string, data []byte) (string, error) {
	if name == "" {
		name = "file"
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, escapeQuotes(name)))
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	part, err := w.CreatePart(h)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(data); err != nil {
		return "", err
	}
	if err := w.WriteField("category", legacyUploadCategory(name, contentType)); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	resp, err := s.http.Do(ctx, http.MethodPost, "/api/files/upload", &buf, w.FormDataContentType())
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 2<<20)
	if err != nil {
		return "", err
	}
	var env resultEnvelope[fileDTO]
	if err := json.Unmarshal(body, &env); err != nil {
		if resp.StatusCode >= 300 {
			return "", httputil.StatusFromResponse(resp, body)
		}
		return "", fmt.Errorf("decode upload: %w", err)
	}
	if env.Code != 1 || env.Data.ID == "" {
		if resp.StatusCode >= 300 {
			return "", httputil.StatusFromResponse(resp, body)
		}
		return "", fmt.Errorf("legacy upload: %s", env.Message)
	}
	return env.Data.ID, nil
}

func (s *Sink) FileExists(ctx context.Context, id string) (bool, error) {
	file, err := s.getFile(ctx, id)
	if err != nil {
		return false, err
	}
	return file != nil, nil
}

// FileMatches reports whether an existing legacy file can be reused for the
// given attachment. Files uploaded without category were stored as "file" and
// are invisible to the legacy timeline, so they must be uploaded again.
func (s *Sink) FileMatches(ctx context.Context, id, name, contentType string) (bool, error) {
	file, err := s.getFile(ctx, id)
	if err != nil || file == nil {
		return false, err
	}
	want := legacyUploadCategory(name, contentType)
	got := strings.ToLower(strings.TrimSpace(file.Category))
	if got == "" {
		got = "file"
	}
	return got == want, nil
}

func legacyUploadCategory(name, contentType string) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	switch {
	case strings.HasPrefix(ct, "image/"):
		return "image"
	case strings.HasPrefix(ct, "video/"):
		return "video"
	case strings.HasPrefix(ct, "audio/"):
		return "audio"
	case ct == "application/pdf":
		return "pdf"
	case ct == "text/markdown" || ct == "text/x-markdown":
		return "markdown"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif":
		return "image"
	case ".mp4":
		return "video"
	case ".mp3", ".flac", ".wav", ".m4a", ".ogg":
		return "audio"
	case ".pdf":
		return "pdf"
	case ".md", ".markdown":
		return "markdown"
	default:
		return "file"
	}
}

func toDTO(id string, in sink.WriteInput) echoDTO {
	layout := strings.TrimSpace(in.Echo.Layout)
	if layout == "" {
		layout = "waterfall"
	}
	dto := echoDTO{
		ID:      id,
		Content: in.Echo.Content,
		Layout:  layout,
		Private: in.Echo.Private,
	}
	if in.Echo.CreatedAt > 0 {
		created := in.Echo.CreatedAt
		dto.CreatedAt = &created
	}
	for _, label := range in.TagIDs {
		if name := strings.TrimSpace(label); name != "" {
			dto.Tags = append(dto.Tags, tagDTO{Name: name})
		}
	}
	for i, fileID := range in.TargetFileIDs {
		dto.EchoFiles = append(dto.EchoFiles, echoFileDTO{FileID: fileID, SortOrder: i})
	}
	if in.Echo.Extension != nil && in.Echo.Extension.Type != "" {
		payload := in.Echo.Extension.Payload
		if payload == nil {
			payload = map[string]any{}
		}
		dto.Extension = &extensionDTO{
			Type:    model.MapNextExtensionType(in.Echo.Extension.Type),
			Payload: payload,
		}
	}
	return dto
}

func escapeQuotes(s string) string {
	return strings.ReplaceAll(s, `"`, `\"`)
}
