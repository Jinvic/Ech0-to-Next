package authcheck

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Jinvic/ech0-to-next/internal/config"
	"github.com/Jinvic/ech0-to-next/internal/legacy"
	"github.com/Jinvic/ech0-to-next/internal/next"
)

func TestVerifyAcceptsRequiredScopes(t *testing.T) {
	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/files" {
			t.Errorf("legacy path = %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 1})
	}))
	t.Cleanup(legacySrv.Close)
	nextSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session": map[string]any{
				"scopes":   NextWriteScopes,
				"audience": "api",
				"user":     map[string]string{"username": "neo"},
			},
		})
	}))
	t.Cleanup(nextSrv.Close)

	token := testJWT(t, map[string]any{
		"username": "old",
		"typ":      "access",
		"scope":    LegacyReadScopes,
		"exp":      time.Now().Add(time.Hour).Unix(),
	})
	got, err := Verify(context.Background(), config.DirectionLegacyToNext, legacy.New(legacySrv.URL, token), next.New(nextSrv.URL, "next"))
	if err != nil {
		t.Fatal(err)
	}
	if got.LegacyUsername != "old" || got.NextUsername != "neo" {
		t.Fatalf("result = %+v", got)
	}
}

func TestVerifyRejectsMissingLegacyScope(t *testing.T) {
	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("legacy probe should not run when scopes are missing")
	}))
	t.Cleanup(legacySrv.Close)
	nextSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session": map[string]any{
				"scopes": NextWriteScopes,
				"user":   map[string]string{"username": "neo"},
			},
		})
	}))
	t.Cleanup(nextSrv.Close)

	token := testJWT(t, map[string]any{
		"typ":   "access",
		"scope": []string{"echo:read", "file:read"},
		"exp":   time.Now().Add(time.Hour).Unix(),
	})
	if _, err := Verify(context.Background(), config.DirectionLegacyToNext, legacy.New(legacySrv.URL, token), next.New(nextSrv.URL, "next")); err == nil {
		t.Fatal("expected missing legacy scope")
	}
}

func TestVerifyRejectsMissingNextScope(t *testing.T) {
	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 1})
	}))
	t.Cleanup(legacySrv.Close)
	nextSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session": map[string]any{
				"scopes": []string{"echo:read", "file:read", "file:write"},
				"user":   map[string]string{"username": "neo"},
			},
		})
	}))
	t.Cleanup(nextSrv.Close)

	token := testJWT(t, map[string]any{
		"typ":   "access",
		"scope": LegacyReadScopes,
		"exp":   time.Now().Add(time.Hour).Unix(),
	})
	if _, err := Verify(context.Background(), config.DirectionLegacyToNext, legacy.New(legacySrv.URL, token), next.New(nextSrv.URL, "next")); err == nil {
		t.Fatal("expected missing next scope")
	}
}

func TestVerifyReverseRejectsMissingLegacyWriteScope(t *testing.T) {
	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("legacy probe should not run when scopes are missing")
	}))
	t.Cleanup(legacySrv.Close)
	nextSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"session": map[string]any{
				"scopes": NextReadScopes,
				"user":   map[string]string{"username": "neo"},
			},
		})
	}))
	t.Cleanup(nextSrv.Close)

	token := testJWT(t, map[string]any{
		"typ":   "access",
		"scope": LegacyReadScopes,
		"exp":   time.Now().Add(time.Hour).Unix(),
	})
	if _, err := Verify(context.Background(), config.DirectionNextToLegacy, legacy.New(legacySrv.URL, token), next.New(nextSrv.URL, "next")); err == nil {
		t.Fatal("expected missing reverse legacy scope")
	}
}

func testJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	return "hdr." + base64.RawURLEncoding.EncodeToString(raw) + ".sig"
}
