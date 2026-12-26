package legacy

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	headerEvent     = "X-Ech0-Event"
	headerTimestamp = "X-Ech0-Timestamp"
	headerSignature = "X-Ech0-Signature"
	sigPrefix       = "sha256="

	TopicCreated = "echo.created"
	TopicUpdated = "echo.updated"
	TopicDeleted = "echo.deleted"
)

type WebhookPayload struct {
	Topic      string          `json:"topic"`
	EventName  string          `json:"event_name"`
	PayloadRaw json.RawMessage `json:"payload_raw"`
	OccurredAt int64           `json:"occurred_at"`
}

type echoEvent struct {
	Echo legacyEcho `json:"Echo"`
}

type legacyEcho struct {
	ID        string           `json:"id"`
	Content   string           `json:"content"`
	Layout    string           `json:"layout"`
	Private   bool             `json:"private"`
	CreatedAt int64            `json:"created_at"`
	Tags      []legacyTag      `json:"tags"`
	EchoFiles []legacyEchoFile `json:"echo_files"`
	Extension *legacyExtension `json:"extension"`
}

type legacyTag struct {
	Name string `json:"name"`
}

type legacyEchoFile struct {
	FileID    string     `json:"file_id"`
	SortOrder int        `json:"sort_order"`
	File      legacyFile `json:"file"`
}

type legacyFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	URL         string `json:"url"`
	StorageType string `json:"storage_type"`
}

type legacyExtension struct {
	Type    string         `json:"type"`
	Payload map[string]any `json:"payload"`
}

func VerifyWebhook(secret string, maxSkew int, req *http.Request, body []byte, now time.Time) error {
	if secret == "" {
		return fmt.Errorf("webhook secret is required")
	}
	rawTS := req.Header.Get(headerTimestamp)
	if rawTS == "" {
		return fmt.Errorf("missing %s", headerTimestamp)
	}
	sec, err := strconv.ParseInt(rawTS, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid %s", headerTimestamp)
	}
	if maxSkew >= 0 {
		diff := now.UTC().Sub(time.Unix(sec, 0).UTC())
		if diff < 0 {
			diff = -diff
		}
		if diff > time.Duration(maxSkew)*time.Second {
			return fmt.Errorf("timestamp outside allowed skew")
		}
	}
	sig := req.Header.Get(headerSignature)
	if !strings.HasPrefix(sig, sigPrefix) {
		return fmt.Errorf("invalid signature header")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig[len(sigPrefix):]), []byte(expected)) {
		return fmt.Errorf("invalid signature")
	}
	return nil
}

func SignBody(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return sigPrefix + hex.EncodeToString(mac.Sum(nil))
}

type ParsedEvent struct {
	Topic  string
	EchoID string
}

func ParseWebhook(req *http.Request, body []byte) (*ParsedEvent, error) {
	var p WebhookPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, fmt.Errorf("unmarshal webhook: %w", err)
	}
	if req != nil {
		if hdr := req.Header.Get(headerEvent); hdr != "" {
			if p.Topic == "" {
				p.Topic = hdr
			} else if p.Topic != hdr {
				return nil, fmt.Errorf("topic mismatch")
			}
		}
	}
	if p.Topic == "" {
		return nil, fmt.Errorf("missing topic")
	}
	switch p.Topic {
	case TopicCreated, TopicUpdated, TopicDeleted:
	default:
		return &ParsedEvent{Topic: p.Topic}, nil
	}
	var ev echoEvent
	if err := json.Unmarshal(p.PayloadRaw, &ev); err != nil {
		return nil, fmt.Errorf("unmarshal payload_raw: %w", err)
	}
	if strings.TrimSpace(ev.Echo.ID) == "" {
		return nil, fmt.Errorf("missing echo id")
	}
	return &ParsedEvent{Topic: p.Topic, EchoID: ev.Echo.ID}, nil
}

func IsEchoTopic(topic string) bool {
	switch topic {
	case TopicCreated, TopicUpdated, TopicDeleted:
		return true
	default:
		return false
	}
}
