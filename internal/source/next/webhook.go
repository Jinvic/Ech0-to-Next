package next

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	headerID        = "webhook-id"
	headerTimestamp = "webhook-timestamp"
	headerSignature = "webhook-signature"

	TopicCreated = "echo.created"
	TopicUpdated = "echo.updated"
	TopicDeleted = "echo.deleted"
)

type ParsedEvent struct {
	Topic  string
	EchoID string
}

type envelope struct {
	Type         string          `json:"type"`
	EchoCreated  *echoWrap       `json:"echoCreated"`
	EchoUpdated  *echoWrap       `json:"echoUpdated"`
	EchoDeleted  *deletedPayload `json:"echoDeleted"`
	EchoCreatedS *echoWrap       `json:"echo_created"`
	EchoUpdatedS *echoWrap       `json:"echo_updated"`
	EchoDeletedS *deletedPayload `json:"echo_deleted"`
}

type echoWrap struct {
	Echo struct {
		ID   string `json:"id"`
		Kind string `json:"kind"`
	} `json:"echo"`
}

type deletedPayload struct {
	ID string `json:"id"`
}

func VerifyWebhook(secret string, maxSkew int, req *http.Request, body []byte, now time.Time) error {
	key, err := decodeSecret(secret)
	if err != nil {
		return err
	}
	eventID := strings.TrimSpace(req.Header.Get(headerID))
	if eventID == "" {
		return fmt.Errorf("missing %s", headerID)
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
	sigHeader := strings.TrimSpace(req.Header.Get(headerSignature))
	if sigHeader == "" {
		return fmt.Errorf("missing %s", headerSignature)
	}
	expected := sign(key, eventID, rawTS, body)
	for _, part := range strings.Fields(sigHeader) {
		scheme, value, ok := strings.Cut(part, ",")
		if !ok || scheme != "v1" {
			continue
		}
		if hmac.Equal([]byte(value), []byte(expected)) {
			return nil
		}
	}
	return fmt.Errorf("invalid signature")
}

func ParseWebhook(body []byte) (*ParsedEvent, error) {
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("unmarshal webhook: %w", err)
	}
	if env.Type == "" {
		return nil, fmt.Errorf("missing type")
	}
	switch env.Type {
	case TopicCreated, TopicUpdated, TopicDeleted:
	default:
		return &ParsedEvent{Topic: env.Type}, nil
	}
	echoID := ""
	kind := ""
	switch env.Type {
	case TopicDeleted:
		payload := env.EchoDeleted
		if payload == nil {
			payload = env.EchoDeletedS
		}
		if payload != nil {
			echoID = payload.ID
		}
	case TopicCreated:
		wrap := env.EchoCreated
		if wrap == nil {
			wrap = env.EchoCreatedS
		}
		if wrap != nil {
			echoID = wrap.Echo.ID
			kind = wrap.Echo.Kind
		}
	case TopicUpdated:
		wrap := env.EchoUpdated
		if wrap == nil {
			wrap = env.EchoUpdatedS
		}
		if wrap != nil {
			echoID = wrap.Echo.ID
			kind = wrap.Echo.Kind
		}
	}
	if strings.TrimSpace(echoID) == "" {
		return nil, fmt.Errorf("missing echo id")
	}
	if kind != "" && kind != "echo" {
		return &ParsedEvent{Topic: env.Type}, nil
	}
	return &ParsedEvent{Topic: env.Type, EchoID: echoID}, nil
}

func IsEchoTopic(topic string) bool {
	switch topic {
	case TopicCreated, TopicUpdated, TopicDeleted:
		return true
	default:
		return false
	}
}

func SignBody(secret, eventID, timestamp string, body []byte) (string, error) {
	key, err := decodeSecret(secret)
	if err != nil {
		return "", err
	}
	return "v1," + sign(key, eventID, timestamp, body), nil
}

func decodeSecret(secret string) ([]byte, error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return nil, fmt.Errorf("webhook secret is required")
	}
	if !strings.HasPrefix(secret, "whsec_") {
		return nil, fmt.Errorf("webhook secret must start with whsec_")
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		return nil, fmt.Errorf("webhook secret is not valid base64")
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("webhook secret is empty")
	}
	return key, nil
}

func sign(key []byte, eventID, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(eventID))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(body)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}
