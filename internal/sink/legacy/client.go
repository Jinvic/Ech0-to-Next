package legacy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"path/filepath"
	"strings"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/sink"
)

type Client struct {
	http *httputil.Client
}

func New(baseURL, token string) *Client {
	return &Client{http: httputil.New(baseURL, token)}
}

func (c *Client) SetLogger(log *slog.Logger) {
	c.http.Log = log
}

type resultEnvelope[T any] struct {
	Code    int    `json:"code"`
	Message string `json:"msg"`
	Data    T      `json:"data"`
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

type fileDTO struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	ContentType string `json:"content_type"`
	Name        string `json:"name"`
}

func (c *Client) GetEcho(ctx context.Context, id string) (*sink.TargetEcho, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/echo/"+id, nil, "")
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
		return nil, fmt.Errorf("decode echo: %w", err)
	}
	if env.Code != 1 {
		if looksNotFound(env.Message) || resp.StatusCode == http.StatusNotFound {
			return nil, sink.ErrNotFound
		}
		return nil, fmt.Errorf("legacy get echo: %s", env.Message)
	}
	if env.Data.ID == "" {
		return nil, sink.ErrNotFound
	}
	return &sink.TargetEcho{ID: env.Data.ID, Version: 0}, nil
}

func (c *Client) CreateEcho(ctx context.Context, in sink.WriteInput) (*sink.TargetEcho, error) {
	return c.writeEcho(ctx, http.MethodPost, toDTO("", in))
}

func (c *Client) UpdateEcho(ctx context.Context, id string, _ int64, in sink.WriteInput) (*sink.TargetEcho, error) {
	return c.writeEcho(ctx, http.MethodPut, toDTO(id, in))
}

func (c *Client) writeEcho(ctx context.Context, method string, dto echoDTO) (*sink.TargetEcho, error) {
	raw, err := json.Marshal(dto)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(ctx, method, "/api/echo", httputil.JSONBody(raw), "application/json")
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

func (c *Client) DeleteEcho(ctx context.Context, id string) error {
	resp, err := c.http.Do(ctx, http.MethodDelete, "/api/echo/"+id, nil, "")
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

func (c *Client) EnsureTag(_ context.Context, label string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return "", fmt.Errorf("tag label is required")
	}
	return label, nil
}

func (c *Client) UploadFile(ctx context.Context, name, contentType string, data []byte) (string, error) {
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
	resp, err := c.http.Do(ctx, http.MethodPost, "/api/files/upload", &buf, w.FormDataContentType())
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

func (c *Client) FileExists(ctx context.Context, id string) (bool, error) {
	file, err := c.getFile(ctx, id)
	if err != nil {
		return false, err
	}
	return file != nil, nil
}

// FileMatches reports whether an existing legacy file can be reused for the
// given attachment. Files uploaded without category were stored as "file" and
// are invisible to the legacy timeline, so they must be uploaded again.
func (c *Client) FileMatches(ctx context.Context, id, name, contentType string) (bool, error) {
	file, err := c.getFile(ctx, id)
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

func (c *Client) getFile(ctx context.Context, id string) (*fileDTO, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/file/"+id, nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 1<<20)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	var env resultEnvelope[fileDTO]
	if err := json.Unmarshal(body, &env); err != nil {
		if resp.StatusCode >= 300 {
			return nil, httputil.StatusFromResponse(resp, body)
		}
		return nil, fmt.Errorf("decode file: %w", err)
	}
	if env.Code != 1 {
		if looksNotFound(env.Message) {
			return nil, nil
		}
		if resp.StatusCode >= 300 {
			return nil, httputil.StatusFromResponse(resp, body)
		}
		return nil, fmt.Errorf("legacy get file: %s", env.Message)
	}
	if env.Data.ID == "" && id == "" {
		return nil, nil
	}
	file := env.Data
	if file.ID == "" {
		file.ID = id
	}
	return &file, nil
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

func looksNotFound(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "not found") ||
		strings.Contains(m, "echo_not_found") ||
		strings.Contains(msg, "不存在") ||
		strings.Contains(msg, "找不到Echo") ||
		strings.Contains(msg, "找不到文件")
}

func escapeQuotes(s string) string {
	return strings.ReplaceAll(s, `"`, `\"`)
}
