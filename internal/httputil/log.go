package httputil

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

const redacted = "[redacted]"

func HeaderMap(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for key, values := range h {
		value := strings.Join(values, ", ")
		if sensitiveHeader(key) {
			value = redacted
		}
		out[key] = value
	}
	return out
}

func BodyForLog(contentType string, body []byte) string {
	if len(body) == 0 {
		return ""
	}
	ct := strings.ToLower(contentType)
	if strings.HasPrefix(ct, "multipart/") ||
		strings.HasPrefix(ct, "application/octet-stream") ||
		!utf8.Valid(body) {
		return "<" + strconv.Itoa(len(body)) + " bytes>"
	}
	return string(body)
}

func sensitiveHeader(key string) bool {
	switch strings.ToLower(key) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	default:
		return false
	}
}
