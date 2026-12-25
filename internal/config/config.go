package config

import (
	"errors"
	"io/fs"
	"os"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Listen    ListenConfig    `yaml:"listen"`
	TLS       TLSConfig       `yaml:"tls"`
	Cache     CacheConfig     `yaml:"cache"`
	Upstreams UpstreamsConfig `yaml:"upstreams"`
	Routes    []RouteConfig   `yaml:"routes"`
	LogLevel  string          `yaml:"log_level"`
	NoTUI     bool            `yaml:"no_tui"`

	// Warnings carries non-fatal notices from Load,
	// e.g. a configured config file that does not
	// exist. main prints them to stderr.
	Warnings []string `yaml:"-"`
}

type ListenConfig struct {
	DoH string `yaml:"doh"`
	DoT string `yaml:"dot"`
	UDP string `yaml:"udp"`
	TCP string `yaml:"tcp"`
}

type TLSConfig struct {
	Cert  string   `yaml:"cert"`
	Key   string   `yaml:"key"`
	Hosts []string `yaml:"hosts"`
}

type CacheConfig struct {
	Enabled bool `yaml:"enabled"`
	Size    int  `yaml:"size"`
	MinTTL  int  `yaml:"min_ttl"`
}

type UpstreamsConfig struct {
	Default string            `yaml:"default"`
	Groups  map[string]string `yaml:"groups"`
}

type RouteConfig struct {
	Name     string   `yaml:"name"`
	Patterns []string `yaml:"patterns"`
}

type Overrides struct {
	DoHAddr  string
	DoTAddr  string
	UDPAddr  string
	LogLevel string
	NoTUI    bool
}

func defaults() *Config {
	return &Config{
		Listen: ListenConfig{DoH: ":443", DoT: ":853", UDP: ":53", TCP: ":53"},
		TLS: TLSConfig{
			Cert:  "certs/dev.localhost.crt",
			Key:   "certs/dev.localhost.key",
			Hosts: []string{"dev.localhost", "localhost", "127.0.0.1", "::1"},
		},
		Cache: CacheConfig{Enabled: true, Size: 4096, MinTTL: 5},
		Upstreams: UpstreamsConfig{
			Default: "udp://114.114.114.114:53",
			Groups:  map[string]string{"proxy": "udp://8.8.8.8:53"},
		},
		Routes:   nil, // 由 routing 包注入默认列表
		LogLevel: "info",
	}
}

// Load merges: defaults <- file <- overrides.
//
// A configured cfgPath that does not exist is not an
// error: Load proceeds with the built-in defaults and
// appends a notice to cfg.Warnings (the spec asks for
// "missing config file: use built-in defaults and log a
// hint"). Any other read or parse error is fatal.
func Load(cfgPath string, ov Overrides) (*Config, error) {
	cfg := defaults()
	if cfgPath != "" {
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				cfg.Warnings = append(cfg.Warnings,
					"config file not found, using defaults: "+cfgPath)
			} else {
				return nil, err
			}
		} else if err := yaml.Unmarshal(data, cfg); err != nil {
			return nil, err
		}
	}
	if ov.DoHAddr != "" {
		cfg.Listen.DoH = ov.DoHAddr
	}
	if ov.DoTAddr != "" {
		cfg.Listen.DoT = ov.DoTAddr
	}
	if ov.UDPAddr != "" {
		cfg.Listen.UDP = ov.UDPAddr
	}
	if ov.LogLevel != "" {
		cfg.LogLevel = ov.LogLevel
	}
	if ov.NoTUI {
		cfg.NoTUI = true
	}
	return cfg, nil
}

// FromEnv reads LOCAL_DOH_* environment variables.
func FromEnv() Overrides {
	ov := Overrides{}
	if v := os.Getenv("LOCAL_DOH_DOH_ADDR"); v != "" {
		ov.DoHAddr = v
	}
	if v := os.Getenv("LOCAL_DOH_DOT_ADDR"); v != "" {
		ov.DoTAddr = v
	}
	if v := os.Getenv("LOCAL_DOH_UDP_ADDR"); v != "" {
		ov.UDPAddr = v
	}
	if v := os.Getenv("LOCAL_DOH_LOG_LEVEL"); v != "" {
		ov.LogLevel = v
	}
	switch os.Getenv("LOCAL_DOH_NO_TUI") {
	case "1", "true", "yes":
		ov.NoTUI = true
	}
	return ov
}
