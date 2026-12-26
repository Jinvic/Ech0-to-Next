package legacy

import (
	"context"
	"encoding/base64"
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

type resultEnvelope[T any] struct {
	Code    int    `json:"code"`
	Message string `json:"msg"`
	Data    T      `json:"data"`
}

type TokenInfo struct {
	Username string
	Scopes   []string
}

type accessClaims struct {
	Username string   `json:"username"`
	Type     string   `json:"typ"`
	Scopes   []string `json:"scope"`
	Expires  int64    `json:"exp"`
}

func (c *Client) InspectToken() (*TokenInfo, error) {
	claims, err := decodeAccessToken(c.http.Token)
	if err != nil {
		return nil, err
	}
	if claims.Type != "access" {
		return nil, fmt.Errorf("legacy token typ is %q, want access", claims.Type)
	}
	if claims.Expires > 0 && time.Now().UTC().Unix() >= claims.Expires {
		return nil, fmt.Errorf("legacy token is expired")
	}
	return &TokenInfo{Username: claims.Username, Scopes: claims.Scopes}, nil
}

func (c *Client) Version(ctx context.Context) (string, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/hello", nil, "")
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
	var env resultEnvelope[struct {
		Version string `json:"version"`
	}]
	if err := json.Unmarshal(body, &env); err != nil {
		return "", fmt.Errorf("decode legacy hello: %w", err)
	}
	if env.Code != 1 {
		return "", fmt.Errorf("legacy hello: %s", env.Message)
	}
	version := strings.TrimSpace(env.Data.Version)
	if version == "" {
		return "", fmt.Errorf("legacy hello missing version")
	}
	return version, nil
}

func (c *Client) ProbeAuth(ctx context.Context) error {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/files?page=1&pageSize=1", nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 1<<20)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return httputil.StatusFromResponse(resp, body)
	}
	if resp.StatusCode >= 300 {
		return httputil.StatusFromResponse(resp, body)
	}
	return nil
}

func decodeAccessToken(token string) (*accessClaims, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("legacy token is not a JWT")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		padded := parts[1]
		if m := len(padded) % 4; m != 0 {
			padded += strings.Repeat("=", 4-m)
		}
		raw, err = base64.URLEncoding.DecodeString(padded)
		if err != nil {
			return nil, fmt.Errorf("legacy token payload: %w", err)
		}
	}
	var claims accessClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, fmt.Errorf("legacy token payload: %w", err)
	}
	return &claims, nil
}

func (c *Client) GetEcho(ctx context.Context, id string) (*model.Echo, error) {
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
		return nil, source.ErrNotFound
	}
	var env resultEnvelope[legacyEcho]
	if err := json.Unmarshal(body, &env); err != nil {
		if resp.StatusCode >= 300 {
			return nil, httputil.StatusFromResponse(resp, body)
		}
		return nil, fmt.Errorf("decode echo: %w", err)
	}
	if env.Code != 1 {
		if looksNotFound(env.Message) || resp.StatusCode == http.StatusNotFound {
			return nil, source.ErrNotFound
		}
		return nil, fmt.Errorf("legacy get echo: %s", env.Message)
	}
	if env.Data.ID == "" {
		return nil, source.ErrNotFound
	}
	echo := mapEcho(env.Data)
	return &echo, nil
}

func (c *Client) DownloadFile(ctx context.Context, att model.Attachment) (string, string, []byte, error) {
	if att.SourceFileID == "" {
		return "", "", nil, fmt.Errorf("missing source file id")
	}
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/file/"+att.SourceFileID+"/stream", nil, "")
	if err != nil {
		return "", "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTemporaryRedirect || resp.StatusCode == http.StatusFound {
		loc := resp.Header.Get("Location")
		if loc == "" {
			return "", "", nil, fmt.Errorf("file redirect missing location")
		}
		return c.downloadURL(ctx, loc, att)
	}
	if resp.StatusCode >= 300 {
		body, _ := httputil.ReadLimited(resp.Body, 1<<20)
		return "", "", nil, httputil.StatusFromResponse(resp, body)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if err != nil {
		return "", "", nil, err
	}
	name := att.Name
	if name == "" {
		name = att.SourceFileID
	}
	ct := att.ContentType
	if ct == "" {
		ct = resp.Header.Get("Content-Type")
	}
	return name, ct, data, nil
}

func (c *Client) downloadURL(ctx context.Context, rawURL string, att model.Attachment) (string, string, []byte, error) {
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
	name := att.Name
	if name == "" {
		name = att.SourceFileID
	}
	ct := att.ContentType
	if ct == "" {
		ct = resp.Header.Get("Content-Type")
	}
	return name, ct, data, nil
}

func looksNotFound(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "not found") ||
		strings.Contains(m, "echo_not_found") ||
		strings.Contains(msg, "不存在") ||
		strings.Contains(msg, "找不到Echo")
}

func mapEcho(in legacyEcho) model.Echo {
	out := model.Echo{
		ID:        in.ID,
		Content:   in.Content,
		Layout:    in.Layout,
		Private:   in.Private,
		CreatedAt: in.CreatedAt,
	}
	for _, tag := range in.Tags {
		if name := strings.TrimSpace(tag.Name); name != "" {
			out.Tags = append(out.Tags, name)
		}
	}
	for _, ef := range in.EchoFiles {
		fileID := ef.File.ID
		if fileID == "" {
			fileID = ef.FileID
		}
		out.Attachments = append(out.Attachments, model.Attachment{
			SourceFileID: fileID,
			Name:         ef.File.Name,
			ContentType:  ef.File.ContentType,
			Size:         ef.File.Size,
			SortOrder:    ef.SortOrder,
			URL:          ef.File.URL,
			StorageType:  ef.File.StorageType,
		})
	}
	sort.SliceStable(out.Attachments, func(i, j int) bool {
		if out.Attachments[i].SortOrder == out.Attachments[j].SortOrder {
			return out.Attachments[i].SourceFileID < out.Attachments[j].SourceFileID
		}
		return out.Attachments[i].SortOrder < out.Attachments[j].SortOrder
	})
	if in.Extension != nil && strings.TrimSpace(in.Extension.Type) != "" {
		out.Extension = &model.Extension{
			Type:          model.MapLegacyExtensionType(in.Extension.Type),
			SchemaVersion: 1,
			Payload:       in.Extension.Payload,
		}
	}
	return out
}
