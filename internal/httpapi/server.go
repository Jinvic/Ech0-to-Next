package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/config"
	"github.com/Jinvic/ech0-to-next/internal/httputil"
	"github.com/Jinvic/ech0-to-next/internal/source/legacy"
	nextsrc "github.com/Jinvic/ech0-to-next/internal/source/next"
	"github.com/Jinvic/ech0-to-next/internal/store"
)

type Server struct {
	Store         *store.Store
	Direction     string
	WebhookSecret string
	MaxSkew       int
	Log           *slog.Logger
	Now           func() time.Time
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /readyz", s.handleHealth)
	switch s.direction() {
	case config.DirectionNextToLegacy:
		mux.HandleFunc("POST /hook/next", s.handleNextHook)
	default:
		mux.HandleFunc("POST /hook/legacy", s.handleLegacyHook)
	}
	return mux
}

func (s *Server) direction() string {
	if s.Direction == "" {
		return config.DirectionLegacyToNext
	}
	return s.Direction
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) handleLegacyHook(w http.ResponseWriter, r *http.Request) {
	body, now, ok := s.readWebhook(w, r)
	if !ok {
		return
	}
	if err := legacy.VerifyWebhook(s.WebhookSecret, s.MaxSkew, r, body, now); err != nil {
		s.log().Warn("webhook verify failed", "err", err)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ev, err := legacy.ParseWebhook(r, body)
	if err != nil {
		s.log().Warn("webhook parse failed", "err", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !legacy.IsEchoTopic(ev.Topic) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ignored"))
		return
	}
	s.enqueue(w, r, ev.Topic == legacy.TopicDeleted, ev.EchoID)
}

func (s *Server) handleNextHook(w http.ResponseWriter, r *http.Request) {
	body, now, ok := s.readWebhook(w, r)
	if !ok {
		return
	}
	if err := nextsrc.VerifyWebhook(s.WebhookSecret, s.MaxSkew, r, body, now); err != nil {
		s.log().Warn("webhook verify failed", "err", err)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ev, err := nextsrc.ParseWebhook(body)
	if err != nil {
		s.log().Warn("webhook parse failed", "err", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if !nextsrc.IsEchoTopic(ev.Topic) || ev.EchoID == "" {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ignored"))
		return
	}
	s.enqueue(w, r, ev.Topic == nextsrc.TopicDeleted, ev.EchoID)
}

func (s *Server) readWebhook(w http.ResponseWriter, r *http.Request) ([]byte, time.Time, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return nil, time.Time{}, false
	}
	s.log().Debug("webhook request",
		"method", r.Method,
		"url", r.URL.RequestURI(),
		"remote", r.RemoteAddr,
		"headers", httputil.HeaderMap(r.Header),
		"body", string(body),
	)
	now := time.Now().UTC()
	if s.Now != nil {
		now = s.Now().UTC()
	}
	return body, now, true
}

func (s *Server) enqueue(w http.ResponseWriter, r *http.Request, deleted bool, echoID string) {
	kind := store.JobUpsert
	if deleted {
		kind = store.JobDelete
	}
	if err := s.Store.Enqueue(r.Context(), kind, echoID); err != nil {
		s.log().Error("enqueue webhook", "err", err)
		http.Error(w, "enqueue failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}
