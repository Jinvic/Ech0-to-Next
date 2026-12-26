package next

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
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

type Client struct {
	http      *httputil.Client
	storageID string
}

func New(baseURL, token string) *Client {
	return &Client{http: httputil.New(baseURL, token)}
}

func (c *Client) SetLogger(log *slog.Logger) {
	c.http.Log = log
}

type echoDTO struct {
	ID          string          `json:"id,omitempty"`
	Kind        string          `json:"kind,omitempty"`
	Content     string          `json:"content,omitempty"`
	Layout      string          `json:"layout,omitempty"`
	Visibility  string          `json:"visibility,omitempty"`
	Tags        []tagRef        `json:"tags,omitempty"`
	Attachments []attachmentDTO `json:"attachments,omitempty"`
	Extension   *extensionDTO   `json:"extension,omitempty"`
	CreateTime  string          `json:"createTime,omitempty"`
	Version     model.FlexInt64 `json:"version,omitempty"`
}

type tagRef struct {
	ID    string `json:"id,omitempty"`
	Label string `json:"label,omitempty"`
}

type attachmentDTO struct {
	Position int     `json:"position"`
	File     fileRef `json:"file"`
}

type fileRef struct {
	ID string `json:"id"`
}

type extensionDTO struct {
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

type SessionInfo struct {
	Username string
	Audience string
	Scopes   []string
}

type sessionEnvelope struct {
	Session struct {
		Scopes   []string `json:"scopes"`
		Audience string   `json:"audience"`
		User     struct {
			Username string `json:"username"`
		} `json:"user"`
	} `json:"session"`
}

func (c *Client) Version(ctx context.Context) (string, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/v1/instance", nil, "")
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
	var inst struct {
		ReleaseVersion string `json:"releaseVersion"`
	}
	if err := json.Unmarshal(body, &inst); err != nil {
		return "", fmt.Errorf("decode next instance: %w", err)
	}
	version := strings.TrimSpace(inst.ReleaseVersion)
	if version == "" {
		return "", fmt.Errorf("next instance missing releaseVersion")
	}
	return version, nil
}

func (c *Client) Session(ctx context.Context) (*SessionInfo, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/v1/auth/session", nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 1<<20)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("next token is invalid")
	}
	if resp.StatusCode >= 300 {
		return nil, httputil.StatusFromResponse(resp, body)
	}
	var env sessionEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("decode next session: %w", err)
	}
	return &SessionInfo{
		Username: env.Session.User.Username,
		Audience: env.Session.Audience,
		Scopes:   env.Session.Scopes,
	}, nil
}

func (c *Client) GetEcho(ctx context.Context, id string) (*sink.TargetEcho, error) {
	dto, err := c.getEchoDTO(ctx, id)
	if err != nil {
		return nil, err
	}
	return &sink.TargetEcho{ID: dto.ID, Version: dto.Version.Int64()}, nil
}

func (c *Client) getEchoDTO(ctx context.Context, id string) (*echoDTO, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/v1/echoes/"+id, nil, "")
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
	var dto echoDTO
	if err := json.Unmarshal(body, &dto); err != nil {
		return nil, fmt.Errorf("decode next echo: %w", err)
	}
	if dto.ID == "" {
		return nil, sink.ErrNotFound
	}
	return &dto, nil
}

func (c *Client) CreateEcho(ctx context.Context, in sink.WriteInput) (*sink.TargetEcho, error) {
	dto := toDTO(in)
	if in.Echo.CreatedAt > 0 {
		dto.CreateTime = time.Unix(in.Echo.CreatedAt, 0).UTC().Format(time.RFC3339)
	}
	return c.writeEcho(ctx, http.MethodPost, "/api/v1/echoes", dto)
}

func (c *Client) UpdateEcho(ctx context.Context, id string, version int64, in sink.WriteInput) (*sink.TargetEcho, error) {
	dto := toDTO(in)
	dto.Kind = ""
	dto.Version = model.FlexInt64(version)
	path := "/api/v1/echoes/" + id + "?updateMask=" + url.QueryEscape(echoUpdateMask)
	return c.writeEcho(ctx, http.MethodPatch, path, dto)
}

func (c *Client) writeEcho(ctx context.Context, method, path string, dto echoDTO) (*sink.TargetEcho, error) {
	raw, err := json.Marshal(dto)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(ctx, method, path, httputil.JSONBody(raw), "application/json")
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
	var out echoDTO
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("decode next write: %w", err)
	}
	return &sink.TargetEcho{ID: out.ID, Version: out.Version.Int64()}, nil
}

func (c *Client) DeleteEcho(ctx context.Context, id string) error {
	resp, err := c.http.Do(ctx, http.MethodDelete, "/api/v1/echoes/"+id, nil, "")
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

func (c *Client) EnsureTag(ctx context.Context, label string) (string, error) {
	raw, err := json.Marshal(tagDTO{Label: label})
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(ctx, http.MethodPost, "/api/v1/tags", httputil.JSONBody(raw), "application/json")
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

func (c *Client) UploadFile(ctx context.Context, name, contentType string, data []byte) (string, error) {
	if name == "" {
		name = "file"
	}
	storageID, err := c.uploadStorageID(ctx)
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
	resp, err := c.http.Do(ctx, http.MethodPost, "/files/upload", &buf, w.FormDataContentType())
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

func (c *Client) uploadStorageID(ctx context.Context) (string, error) {
	if c.storageID != "" {
		return c.storageID, nil
	}
	resp, err := c.http.Do(ctx, http.MethodGet, "/files/storages", nil, "")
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
	c.storageID = id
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

func (c *Client) FileExists(ctx context.Context, id string) (bool, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/v1/files/"+id, nil, "")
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

func toDTO(in sink.WriteInput) echoDTO {
	layout := strings.TrimSpace(in.Echo.Layout)
	if layout == "" {
		layout = "waterfall"
	}
	dto := echoDTO{
		Kind:       model.KindEcho,
		Content:    in.Echo.Content,
		Layout:     layout,
		Visibility: in.Echo.Visibility(),
	}
	for _, id := range in.TagIDs {
		dto.Tags = append(dto.Tags, tagRef{ID: id})
	}
	for i, fileID := range in.TargetFileIDs {
		dto.Attachments = append(dto.Attachments, attachmentDTO{
			Position: i,
			File:     fileRef{ID: fileID},
		})
	}
	if in.Echo.Extension != nil && in.Echo.Extension.Type != "" {
		dto.Extension = &extensionDTO{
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
