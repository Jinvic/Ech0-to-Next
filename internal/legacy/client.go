package legacy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/httputil"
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

func (c *Client) AsSource() *Source {
	return &Source{Client: c}
}

func (c *Client) AsSink() *Sink {
	return &Sink{Client: c}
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

type fileDTO struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	ContentType string `json:"content_type"`
	Name        string `json:"name"`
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

func (c *Client) getEcho(ctx context.Context, id string) (*legacyEcho, int, error) {
	resp, err := c.http.Do(ctx, http.MethodGet, "/api/echo/"+id, nil, "")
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
	var env resultEnvelope[legacyEcho]
	if err := json.Unmarshal(body, &env); err != nil {
		if resp.StatusCode >= 300 {
			return nil, resp.StatusCode, httputil.StatusFromResponse(resp, body)
		}
		return nil, resp.StatusCode, fmt.Errorf("decode echo: %w", err)
	}
	if env.Code != 1 {
		if looksNotFound(env.Message) || resp.StatusCode == http.StatusNotFound {
			return nil, resp.StatusCode, errNotFound
		}
		return nil, resp.StatusCode, fmt.Errorf("legacy get echo: %s", env.Message)
	}
	if env.Data.ID == "" {
		return nil, resp.StatusCode, errNotFound
	}
	echo := env.Data
	return &echo, resp.StatusCode, nil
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

var errNotFound = fmt.Errorf("legacy echo not found")

func looksNotFound(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "not found") ||
		strings.Contains(m, "echo_not_found") ||
		strings.Contains(msg, "不存在") ||
		strings.Contains(msg, "找不到Echo") ||
		strings.Contains(msg, "找不到文件")
}
