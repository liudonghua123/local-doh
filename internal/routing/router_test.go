package routing

import (
	"testing"

	"local-doh/internal/config"
)

func TestMatch(t *testing.T) {
	r, err := NewRouter("default", []config.RouteConfig{
		{Name: "proxy", Patterns: []string{`(^|\.)wikipedia\.org$`, `^accounts\.google\.com\.[a-z]{2,}(\.[a-z]{2})?$`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		qname string
		group string
		ok    bool
	}{
		{"en.wikipedia.org", "proxy", true},
		{"wikipedia.org", "proxy", true},
		{"zh.m.wikipedia.org", "proxy", true},
		{"notwikipedia.org", "", false},
		{"accounts.google.com.hk", "proxy", true},
		{"accounts.google.com", "", false},
		{"example.com", "", false},
	}
	for _, c := range cases {
		g, ok := r.Match(c.qname)
		if ok != c.ok || g != c.group {
			t.Errorf("Match(%q) = (%q,%v), want (%q,%v)", c.qname, g, ok, c.group, c.ok)
		}
	}
}

func TestMatchCaseAndTrailingDot(t *testing.T) {
	r, _ := NewRouter("default", []config.RouteConfig{
		{Name: "g", Patterns: []string{`^example\.com$`}},
	})
	if g, ok := r.Match("EXAMPLE.com."); !ok || g != "g" {
		t.Fatalf("case/trailing dot handling failed: %q %v", g, ok)
	}
}

func TestInvalidRegex(t *testing.T) {
	if _, err := NewRouter("default", []config.RouteConfig{
		{Name: "bad", Patterns: []string{"(["}},
	}); err == nil {
		t.Fatal("expected error for invalid regex")
	}
}

func TestDefaultRoutesCover(t *testing.T) {
	r, err := NewRouter("default", DefaultRoutes())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"en.wikipedia.org", "www.google.com", "hub.docker.com",
		"huggingface.co", "claude.ai", "github.com", "chatgpt.com", "cdn.jsdelivr.net",
		"chrome.google.com", "czh.wikivoyage.org"} {
		if _, ok := r.Match(d); !ok {
			t.Errorf("default routes should cover %q", d)
		}
	}
}
