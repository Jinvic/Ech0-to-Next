package next

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/model"
	"github.com/Jinvic/ech0-to-next/internal/source"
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

type echoDTO struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	Status      string          `json:"status"`
	Content     string          `json:"content"`
	Layout      string          `json:"layout"`
	Visibility  string          `json:"visibility"`
	Tags        []tagRef        `json:"tags"`
	Attachments []attachmentDTO `json:"attachments"`
	Extension   *extensionDTO   `json:"extension"`
	CreateTime  string          `json:"createTime"`
}

type tagRef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type attachmentDTO struct {
	Position int     `json:"position"`
	File     fileRef `json:"file"`
}

type fileRef struct {
	ID       string          `json:"id"`
	Label    string          `json:"label"`
	MimeType string          `json:"mimeType"`
	Size     model.FlexInt64 `json:"sizeBytes"`
	URL      string          `json:"externalUrl"`
}

type extensionDTO struct {
	Type          string         `json:"type"`
	SchemaVersion int            `json:"schemaVersion"`
	Payload       map[string]any `json:"payload"`
}

type fileDTO struct {
	ID       string          `json:"id"`
	Label    string          `json:"label"`
	MimeType string          `json:"mimeType"`
	Size     model.FlexInt64 `json:"sizeBytes"`
}

func (c *Client) GetEcho(ctx context.Context, id string) (*model.Echo, error) {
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
		return nil, source.ErrNotFound
	}
	if resp.StatusCode >= 300 {
		return nil, httputil.StatusFromResponse(resp, body)
	}
	var dto echoDTO
	if err := json.Unmarshal(body, &dto); err != nil {
		return nil, fmt.Errorf("decode next echo: %w", err)
	}
	if dto.ID == "" {
		return nil, source.ErrNotFound
	}
	if kind := strings.TrimSpace(dto.Kind); kind != "" && kind != model.KindEcho {
		return nil, source.ErrSkip
	}
	if strings.EqualFold(strings.TrimSpace(dto.Status), "draft") {
		return nil, source.ErrSkip
	}
	echo := mapEcho(dto)
	return &echo, nil
}

func (c *Client) DownloadFile(ctx context.Context, att model.Attachment) (string, string, []byte, error) {
	if att.SourceFileID == "" {
		return "", "", nil, fmt.Errorf("missing source file id")
	}
	name, contentType := att.Name, att.ContentType
	if name == "" || contentType == "" {
		if meta, err := c.getFile(ctx, att.SourceFileID); err == nil {
			if name == "" {
				name = meta.Label
			}
			if contentType == "" {
				contentType = meta.MimeType
			}
		}
	}
	resp, err := c.http.Do(ctx, http.MethodGet, "/files/"+att.SourceFileID+"/content", nil, "")
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusFound {
		loc := resp.Header.Get("Location")
		if loc == "" {
			return "", "", nil, fmt.Errorf("file redirect missing location")
		}
		return c.downloadURL(ctx, loc, name, contentType, att.SourceFileID)
	}
	if resp.StatusCode >= 300 {
		body, _ := httputil.ReadLimited(resp.Body, 1<<20)
		return "", "", nil, httputil.StatusFromResponse(resp, body)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return "", "", nil, err
	}
	if name == "" {
		name = att.SourceFileID
	}
	if contentType == "" {
		contentType = resp.Header.Get("Content-Type")
	}
	return name, contentType, data, nil
}

func (c *Client) getFile(ctx context.Context, id string) (*fileDTO, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/v1/files/"+id, nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 1<<20)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return nil, httputil.StatusFromResponse(resp, body)
	}
	var dto fileDTO
	if err := json.Unmarshal(body, &dto); err != nil {
		return nil, fmt.Errorf("decode next file: %w", err)
	}
	return &dto, nil
}

func (c *Client) downloadURL(ctx context.Context, rawURL, name, contentType, fallback string) (string, string, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", nil, err
	}
	resp, err := c.http.DoRequest(req)
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := httputil.ReadLimited(resp.Body, 1<<20)
		return "", "", nil, httputil.StatusFromResponse(resp, body)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return "", "", nil, err
	}
	if name == "" {
		name = fallback
	}
	if contentType == "" {
		contentType = resp.Header.Get("Content-Type")
	}
	return name, contentType, data, nil
}

func mapEcho(in echoDTO) model.Echo {
	out := model.Echo{
		ID:        in.ID,
		Content:   in.Content,
		Layout:    in.Layout,
		Private:   nextPrivate(in.Visibility),
		CreatedAt: parseCreateTime(in.CreateTime),
	}
	for _, tag := range in.Tags {
		if label := strings.TrimSpace(tag.Label); label != "" {
			out.Tags = append(out.Tags, label)
		}
	}
	for _, item := range in.Attachments {
		out.Attachments = append(out.Attachments, model.Attachment{
			SourceFileID: item.File.ID,
			Name:         item.File.Label,
			ContentType:  item.File.MimeType,
			Size:         item.File.Size.Int64(),
			SortOrder:    item.Position,
			URL:          item.File.URL,
		})
	}
	sort.SliceStable(out.Attachments, func(i, j int) bool {
		if out.Attachments[i].SortOrder == out.Attachments[j].SortOrder {
			return out.Attachments[i].SourceFileID < out.Attachments[j].SourceFileID
		}
		return out.Attachments[i].SortOrder < out.Attachments[j].SortOrder
	})
	if in.Extension != nil && strings.TrimSpace(in.Extension.Type) != "" {
		schema := in.Extension.SchemaVersion
		if schema == 0 {
			schema = 1
		}
		out.Extension = &model.Extension{
			Type:          model.MapNextExtensionType(in.Extension.Type),
			SchemaVersion: schema,
			Payload:       in.Extension.Payload,
		}
	}
	return out
}

func nextPrivate(visibility string) bool {
	switch strings.ToLower(strings.TrimSpace(visibility)) {
	case "private", "protected":
		return true
	default:
		return false
	}
}

func parseCreateTime(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return ts.UTC().Unix()
	}
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC().Unix()
	}
	return 0
}
