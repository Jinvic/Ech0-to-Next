package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadExpandsEnvAndDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := `
direction: legacy_to_next
legacy:
  base_url: https://old.example.com/
  token: "${TEST_LEGACY_TOKEN}"
  webhook_secret: "${TEST_LEGACY_SECRET}"
next:
  base_url: https://next.example.com
  token: "${TEST_NEXT_TOKEN}"
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_LEGACY_TOKEN", "legacy-token")
	t.Setenv("TEST_LEGACY_SECRET", "legacy-secret")
	t.Setenv("TEST_NEXT_TOKEN", "next-token")

	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Legacy.Token != "legacy-token" || cfg.Next.Token != "next-token" {
		t.Fatalf("tokens not expanded: %+v", cfg)
	}
	if cfg.Legacy.BaseURL != "https://old.example.com" {
		t.Fatalf("base url = %q", cfg.Legacy.BaseURL)
	}
	if cfg.Listen != ":8787" {
		t.Fatalf("listen = %q", cfg.Listen)
	}
}

func TestValidateNextToLegacyRequiresNextSecret(t *testing.T) {
	cfg := Config{
		Direction: DirectionNextToLegacy,
		Legacy:    Endpoint{BaseURL: "https://old.example.com", Token: "a"},
		Next:      Endpoint{BaseURL: "https://next.example.com", Token: "b"},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected missing next webhook secret to fail")
	}
	cfg.Next.WebhookSecret = "whsec_abc"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}
