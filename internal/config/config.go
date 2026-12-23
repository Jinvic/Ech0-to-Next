package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	DirectionLegacyToNext = "legacy_to_next"
	DirectionNextToLegacy = "next_to_legacy"
)

type Config struct {
	Direction         string        `yaml:"direction"`
	Listen            string        `yaml:"listen"`
	DataDir           string        `yaml:"data_dir"`
	LogLevel          string        `yaml:"log_level"`
	ReconcileInterval time.Duration `yaml:"reconcile_interval"`
	WebhookMaxSkew    int           `yaml:"webhook_max_skew"`
	Legacy            Endpoint      `yaml:"legacy"`
	Next              Endpoint      `yaml:"next"`
}

type Endpoint struct {
	BaseURL       string `yaml:"base_url"`
	Token         string `yaml:"token"`
	WebhookSecret string `yaml:"webhook_secret"`
}

func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	expanded := os.Expand(string(raw), func(key string) string {
		return os.Getenv(key)
	})
	var cfg Config
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Direction == "" {
		c.Direction = DirectionLegacyToNext
	}
	if c.Listen == "" {
		c.Listen = ":8787"
	}
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	if c.ReconcileInterval <= 0 {
		c.ReconcileInterval = 5 * time.Minute
	}
	if c.WebhookMaxSkew == 0 {
		c.WebhookMaxSkew = 300
	}
	c.Legacy.BaseURL = strings.TrimRight(strings.TrimSpace(c.Legacy.BaseURL), "/")
	c.Next.BaseURL = strings.TrimRight(strings.TrimSpace(c.Next.BaseURL), "/")
}

func (c *Config) Validate() error {
	switch c.Direction {
	case DirectionLegacyToNext:
	case DirectionNextToLegacy:
		return fmt.Errorf("direction %q is reserved but not implemented", c.Direction)
	default:
		return fmt.Errorf("invalid direction %q", c.Direction)
	}
	if err := validateURL("legacy.base_url", c.Legacy.BaseURL); err != nil {
		return err
	}
	if strings.TrimSpace(c.Legacy.Token) == "" {
		return fmt.Errorf("legacy.token is required")
	}
	if strings.TrimSpace(c.Legacy.WebhookSecret) == "" {
		return fmt.Errorf("legacy.webhook_secret is required")
	}
	if err := validateURL("next.base_url", c.Next.BaseURL); err != nil {
		return err
	}
	if strings.TrimSpace(c.Next.Token) == "" {
		return fmt.Errorf("next.token is required")
	}
	return nil
}

func validateURL(name, raw string) error {
	if raw == "" {
		return fmt.Errorf("%s is required", name)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%s must be http or https", name)
	}
	if u.Host == "" {
		return fmt.Errorf("%s host is required", name)
	}
	return nil
}
