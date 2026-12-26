package next

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/sink"
)

// echoUpdateMask names every writable Echo field. Next treats an update as a
// replacement of the listed fields; omitting the mask lets the gateway infer
// leaf paths such as extension.type, which the service does not apply.
const echoUpdateMask = "title,content,layout,visibility,attachments,tags,extension"

type Sink struct {
	*Client
}

type writeEchoDTO struct {
	ID          string             `json:"id,omitempty"`
	Kind        string             `json:"kind,omitempty"`
	Content     string             `json:"content,omitempty"`
	Layout      string             `json:"layout,omitempty"`
	Visibility  string             `json:"visibility,omitempty"`
	Tags        []writeTagRef      `json:"tags,omitempty"`
	Attachments []writeAttachment  `json:"attachments,omitempty"`
	Extension   *writeExtensionDTO `json:"extension,omitempty"`
	CreateTime  string             `json:"createTime,omitempty"`
	Version     model.FlexInt64    `json:"version,omitempty"`
}

type writeTagRef struct {
	ID    string `json:"id,omitempty"`
	Label string `json:"label,omitempty"`
}

type writeAttachment struct {
	Position int          `json:"position"`
	File     writeFileRef `json:"file"`
}

type writeFileRef struct {
	ID string `json:"id"`
}

type writeExtensionDTO struct {
	Type          string         `json:"type"`
	SchemaVersion int            `json:"schemaVersion,omitempty"`
	Payload       map[string]any `json:"payload,omitempty"`
}

type tagDTO struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type uploadResponse struct {
	Files []struct {
		ID string `json:"id"`
	} `json:"files"`
}

type storageListResponse struct {
	Storages []storageMount `json:"storages"`
	Default  string         `json:"default"`
}

type storageMount struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
	Ready   bool   `json:"ready"`
}

func (s *Sink) GetEcho(ctx context.Context, id string) (*sink.TargetEcho, error) {
	dto, _, err := s.getEchoDTO(ctx, id)
	if err != nil {
		if errors.Is(err, errNotFound) {
			return nil, sink.ErrNotFound
		}
		return nil, err
	}
	return &sink.TargetEcho{ID: dto.ID, Version: dto.Version.Int64()}, nil
}

func (s *Sink) CreateEcho(ctx context.Context, in sink.WriteInput) (*sink.TargetEcho, error) {
	dto := toDTO(in)
	if in.Echo.CreatedAt > 0 {
		dto.CreateTime = time.Unix(in.Echo.CreatedAt, 0).UTC().Format(time.RFC3339)
	}
	return s.writeEcho(ctx, http.MethodPost, "/api/v1/echoes", dto)
}

func (s *Sink) UpdateEcho(ctx context.Context, id string, version int64, in sink.WriteInput) (*sink.TargetEcho, error) {
	dto := toDTO(in)
	dto.Kind = ""
	dto.Version = model.FlexInt64(version)
	path := "/api/v1/echoes/" + id + "?updateMask=" + url.QueryEscape(echoUpdateMask)
	return s.writeEcho(ctx, http.MethodPatch, path, dto)
}

func (s *Sink) writeEcho(ctx context.Context, method, path string, dto writeEchoDTO) (*sink.TargetEcho, error) {
	raw, err := json.Marshal(dto)
	if err != nil {
		return nil, err
	}
	resp, err := s.http.Do(ctx, method, path, httputil.JSONBody(raw), "application/json")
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
	if resp.StatusCode >= 300 {
		return nil, httputil.StatusFromResponse(resp, body)
	}
	var out writeEchoDTO
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode next write: %w", err)
	}
	return &sink.TargetEcho{ID: out.ID, Version: out.Version.Int64()}, nil
}

func (s *Sink) DeleteEcho(ctx context.Context, id string) error {
	resp, err := s.http.Do(ctx, http.MethodDelete, "/api/v1/echoes/"+id, nil, "")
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
	if resp.StatusCode >= 300 {
		return httputil.StatusFromResponse(resp, body)
	}
	return nil
}

func (s *Sink) EnsureTag(ctx context.Context, label string) (string, error) {
	raw, err := json.Marshal(tagDTO{Label: label})
	if err != nil {
		return "", err
	}
	resp, err := s.http.Do(ctx, http.MethodPost, "/api/v1/tags", httputil.JSONBody(raw), "application/json")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 1<<20)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", httputil.StatusFromResponse(resp, body)
	}
	var tag tagDTO
	if err := json.Unmarshal(body, &tag); err != nil {
		return "", fmt.Errorf("decode tag: %w", err)
	}
	if tag.ID == "" {
		return "", fmt.Errorf("tag create returned empty id")
	}
	return tag.ID, nil
}

func (s *Sink) UploadFile(ctx context.Context, name, contentType string, data []byte) (string, error) {
	if name == "" {
		name = "file"
	}
	storageID, err := s.uploadStorageID(ctx)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("storage", storageID); err != nil {
		return "", err
	}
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
	if err := w.Close(); err != nil {
		return "", err
	}
	resp, err := s.http.Do(ctx, http.MethodPost, "/files/upload", &buf, w.FormDataContentType())
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 2<<20)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", httputil.StatusFromResponse(resp, body)
	}
	var out uploadResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("decode upload: %w", err)
	}
	if len(out.Files) == 0 || out.Files[0].ID == "" {
		return "", fmt.Errorf("upload returned no file id")
	}
	return out.Files[0].ID, nil
}

func (s *Sink) uploadStorageID(ctx context.Context) (string, error) {
	if s.storageID != "" {
		return s.storageID, nil
	}
	resp, err := s.http.Do(ctx, http.MethodGet, "/files/storages", nil, "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 1<<20)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 300 {
		return "", httputil.StatusFromResponse(resp, body)
	}
	var list storageListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		return "", fmt.Errorf("decode storages: %w", err)
	}
	id := pickUploadStorage(list)
	if id == "" {
		return "", fmt.Errorf("next has no writable storage")
	}
	s.storageID = id
	return id, nil
}

func pickUploadStorage(list storageListResponse) string {
	usable := make([]storageMount, 0, len(list.Storages))
	for _, item := range list.Storages {
		if strings.TrimSpace(item.ID) == "" || !item.Enabled || !item.Ready {
			continue
		}
		usable = append(usable, item)
	}
	if preferred := strings.TrimSpace(list.Default); preferred != "" {
		for _, item := range usable {
			if item.ID == preferred {
				return item.ID
			}
		}
	}
	for _, item := range usable {
		if item.Type == "local" || item.ID == "local" {
			return item.ID
		}
	}
	if len(usable) > 0 {
		return usable[0].ID
	}
	return ""
}

func (s *Sink) FileExists(ctx context.Context, id string) (bool, error) {
	resp, err := s.http.Do(ctx, http.MethodGet, "/api/v1/files/"+id, nil, "")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode >= 300 {
		return false, httputil.StatusFromResponse(resp, nil)
	}
	return true, nil
}

func (s *Sink) FileMatches(context.Context, string, string, string) (bool, error) {
	return true, nil
}

func toDTO(in sink.WriteInput) writeEchoDTO {
	layout := strings.TrimSpace(in.Echo.Layout)
	if layout == "" {
		layout = "waterfall"
	}
	dto := writeEchoDTO{
		Kind:       model.KindEcho,
		Content:    in.Echo.Content,
		Layout:     layout,
		Visibility: in.Echo.Visibility(),
	}
	for _, id := range in.TagIDs {
		dto.Tags = append(dto.Tags, writeTagRef{ID: id})
	}
	for i, fileID := range in.TargetFileIDs {
		dto.Attachments = append(dto.Attachments, writeAttachment{
			Position: i,
			File:     writeFileRef{ID: fileID},
		})
	}
	if in.Echo.Extension != nil && in.Echo.Extension.Type != "" {
		dto.Extension = &writeExtensionDTO{
			Type:          in.Echo.Extension.Type,
			SchemaVersion: in.Echo.Extension.SchemaVersion,
			Payload:       in.Echo.Extension.Payload,
		}
	}
	return dto
}

func escapeQuotes(s string) string {
	return strings.ReplaceAll(s, `"`, `\"`)
}
