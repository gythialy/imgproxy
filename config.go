package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Duration struct {
	time.Duration
}

func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	var raw string
	if err := node.Decode(&raw); err != nil {
		return err
	}
	if raw == "" {
		return nil
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	d.Duration = parsed
	return nil
}

type Config struct {
	Listen      string   `yaml:"listen"`
	RoutePrefix string   `yaml:"route_prefix"`
	RulesDirs   []string `yaml:"rules_dirs"`
	LogLevel    string   `yaml:"log_level"`
	Cache       struct {
		Dir         string   `yaml:"dir"`
		TTL         Duration `yaml:"ttl"`
		NegativeTTL Duration `yaml:"negative_ttl"`
		MaxEntry    int64    `yaml:"max_entry_bytes"`
		MaxSize     int64    `yaml:"max_size_bytes"`
	} `yaml:"cache"`
	AccessLog struct {
		Enabled    bool    `yaml:"enabled"`
		OnlyErrors bool    `yaml:"only_errors"`
		Sample     float64 `yaml:"sample"`
	} `yaml:"access_log"`
	Fetch struct {
		Timeout          Duration `yaml:"timeout"`
		MaxRedirects     int      `yaml:"max_redirects"`
		UserAgent        string   `yaml:"user_agent"`
		AllowUnmatched   bool     `yaml:"allow_unmatched"`
		DefaultReferer   string   `yaml:"default_referer"`
		FollowRedirects  bool     `yaml:"follow_redirects"`
		MaxResponseBytes int64    `yaml:"max_response_bytes"`
	} `yaml:"fetch"`
}

func defaultConfig() *Config {
	cfg := &Config{
		Listen:      ":8080",
		RoutePrefix: "/img",
		RulesDirs:   []string{"rules.d"},
		LogLevel:    "info",
	}
	cfg.Cache.Dir = "cache"
	cfg.Cache.TTL = Duration{7 * 24 * time.Hour}
	cfg.Cache.NegativeTTL = Duration{5 * time.Minute}
	cfg.Cache.MaxEntry = 20 << 20
	cfg.Cache.MaxSize = 2 << 30
	cfg.AccessLog.Enabled = true
	cfg.AccessLog.Sample = 1
	cfg.Fetch.Timeout = Duration{10 * time.Second}
	cfg.Fetch.MaxRedirects = 5
	cfg.Fetch.UserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	cfg.Fetch.FollowRedirects = true
	cfg.Fetch.MaxResponseBytes = 20 << 20
	return cfg
}

func loadConfig(path string) (*Config, error) {
	cfg := defaultConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return nil, err
	}
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.RoutePrefix == "" || cfg.RoutePrefix[0] != '/' {
		return nil, fmt.Errorf("route_prefix must start with '/': %q", cfg.RoutePrefix)
	}
	if len(cfg.RulesDirs) == 0 {
		return nil, errors.New("rules_dirs must not be empty")
	}
	return cfg, nil
}
