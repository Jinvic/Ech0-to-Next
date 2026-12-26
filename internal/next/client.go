package next

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/model"
)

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

func (c *Client) AsSource() *Source {
	return &Source{Client: c}
}

func (c *Client) AsSink() *Sink {
	return &Sink{Client: c}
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
	Version     model.FlexInt64 `json:"version"`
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

func (c *Client) getEchoDTO(ctx context.Context, id string) (*echoDTO, int, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/v1/echoes/"+id, nil, "")
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := httputil.ReadLimited(resp.Body, 8<<20)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, resp.StatusCode, errNotFound
	}
	if resp.StatusCode >= 300 {
		return nil, resp.StatusCode, httputil.StatusFromResponse(resp, body)
	}
	var dto echoDTO
	if err := json.Unmarshal(body, &dto); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("decode next echo: %w", err)
	}
	if dto.ID == "" {
		return nil, resp.StatusCode, errNotFound
	}
	return &dto, resp.StatusCode, nil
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

var errNotFound = fmt.Errorf("next echo not found")
