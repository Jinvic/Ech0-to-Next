package httputil

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	HTTP    *http.Client
	BaseURL string
	Token   string
	Log     *slog.Logger
}

func New(baseURL, token string) *Client {
	return &Client{
		HTTP:    &http.Client{Timeout: 60 * time.Second},
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
	}
}

type StatusError struct {
	Status     int
	Body       string
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("http %d: %s", e.Status, strings.TrimSpace(e.Body))
}

func (e *StatusError) NotFound() bool {
	return e.Status == http.StatusNotFound
}

func (e *StatusError) Conflict() bool {
	return e.Status == http.StatusConflict
}

func (e *StatusError) TooMany() bool {
	return e.Status == http.StatusTooManyRequests
}

func (c *Client) Do(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return c.DoRequest(req)
}

func (c *Client) DoRequest(req *http.Request) (*http.Response, error) {
	if err := c.logRequest(req); err != nil {
		return nil, err
	}
	return c.HTTP.Do(req)
}

func (c *Client) logRequest(req *http.Request) error {
	log := c.logger()
	if !log.Enabled(req.Context(), slog.LevelDebug) {
		return nil
	}
	var raw []byte
	if req.Body != nil {
		var err error
		raw, err = io.ReadAll(req.Body)
		_ = req.Body.Close()
		if err != nil {
			return err
		}
		req.Body = io.NopCloser(bytes.NewReader(raw))
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(raw)), nil
		}
		req.ContentLength = int64(len(raw))
	}
	log.Debug("api request",
		"method", req.Method,
		"url", req.URL.String(),
		"headers", HeaderMap(req.Header),
		"body", BodyForLog(req.Header.Get("Content-Type"), raw),
	)
	return nil
}

func (c *Client) logger() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, limit))
}

func JSONBody(v []byte) io.Reader {
	return bytes.NewReader(v)
}

func ParseRetryAfter(h http.Header) time.Duration {
	raw := strings.TrimSpace(h.Get("Retry-After"))
	if raw == "" {
		return 0
	}
	if sec, err := strconv.Atoi(raw); err == nil && sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if t, err := http.ParseTime(raw); err == nil {
		d := time.Until(t)
		if d > 0 {
			return d
		}
	}
	return 0
}

func StatusFromResponse(resp *http.Response, body []byte) *StatusError {
	return &StatusError{
		Status:     resp.StatusCode,
		Body:       string(body),
		RetryAfter: ParseRetryAfter(resp.Header),
	}
}
