package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDefaults(t *testing.T) {
	cfg, err := Load("", Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen.DoH != ":443" || cfg.Listen.DoT != ":853" || cfg.Listen.UDP != ":53" {
		t.Fatalf("default listen wrong: %+v", cfg.Listen)
	}
	if cfg.Upstreams.Default != "udp://114.114.114.114:53" {
		t.Fatalf("default upstream wrong: %q", cfg.Upstreams.Default)
	}
	if cfg.Upstreams.Groups["proxy"] != "udp://8.8.8.8:53" {
		t.Fatalf("proxy group wrong: %q", cfg.Upstreams.Groups["proxy"])
	}
	if !cfg.Cache.Enabled || cfg.Cache.MinTTL != 5 {
		t.Fatalf("cache defaults wrong: %+v", cfg.Cache)
	}
}

func TestFileOverridesDefaults(t *testing.T) {
	p := writeTemp(t, "listen:\n  doh: \":8443\"\ncache:\n  enabled: false\n")
	cfg, err := Load(p, Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen.DoH != ":8443" {
		t.Fatalf("file override failed: %q", cfg.Listen.DoH)
	}
	if cfg.Cache.Enabled {
		t.Fatal("cache should be disabled")
	}
	if cfg.Listen.DoT != ":853" {
		t.Fatal("unset field should keep default")
	}
}

func TestOverridesBeatFile(t *testing.T) {
	p := writeTemp(t, "listen:\n  doh: \":8443\"\nlog_level: \"debug\"\n")
	cfg, err := Load(p, Overrides{DoHAddr: ":9999", LogLevel: "warn"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen.DoH != ":9999" {
		t.Fatalf("CLI should beat file: %q", cfg.Listen.DoH)
	}
	if cfg.LogLevel != "warn" {
		t.Fatalf("log level override failed: %q", cfg.LogLevel)
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("LOCAL_DOH_DOH_ADDR", ":7000")
	t.Setenv("LOCAL_DOH_LOG_LEVEL", "debug")
	t.Setenv("LOCAL_DOH_NO_TUI", "1")
	o := FromEnv()
	if o.DoHAddr != ":7000" || o.LogLevel != "debug" || !o.NoTUI {
		t.Fatalf("env parse wrong: %+v", o)
	}
}
