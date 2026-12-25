package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"local-doh/internal/server"
)

// withColor forces ANSI output regardless of the test
// environment's TTY status, so color paths are exercised.
func withColor(t *testing.T) {
	t.Helper()
	lipgloss.SetColorProfile(termenv.ANSI256)
}

func TestLogLineHitContainsParts(t *testing.T) {
	withColor(t)
	e := server.QueryLog{
		Time:  time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC),
		Name:  "proxy.example.",
		QType: "A",
		Route: "proxy",
		Proto: "doh",
		Dur:   5 * time.Millisecond,
	}
	line := LogLine(e)
	if !strings.Contains(line, "proxy.example.") {
		t.Fatalf("line %q missing name", line)
	}
	if !strings.Contains(line, "[proxy]") {
		t.Fatalf("line %q missing route tag", line)
	}
	if !strings.Contains(line, "\x1b[") {
		t.Fatal("expected ANSI colors in line")
	}
	if !strings.Contains(stripANSI(line), "5ms") {
		t.Fatalf("line %q missing duration", line)
	}
	if !strings.Contains(stripANSI(line), "15:04:05") {
		t.Fatalf("line %q missing formatted time", line)
	}
}

func TestLogLineMissIsGray(t *testing.T) {
	withColor(t)
	e := server.QueryLog{Name: "miss.example.", QType: "AAAA", Route: "default", Proto: "udp", Dur: time.Millisecond}
	line := LogLine(e)
	if !strings.Contains(line, "[default]") {
		t.Fatalf("line %q missing default tag", line)
	}
	// Gray renders as ESC[38;5;8m (8-bit) or ESC[90m (bright SGR)
	if !strings.Contains(line, "\x1b[38;5;8m") && !strings.Contains(line, "\x1b[90m") {
		t.Fatalf("line %q missing gray color for miss", line)
	}
	if strings.Contains(line, "\x1b[38;5;10m") || strings.Contains(line, "\x1b[92m") {
		t.Fatalf("line %q should not be green for miss", line)
	}
}

func TestLogLineHitIsGreen(t *testing.T) {
	withColor(t)
	e := server.QueryLog{Name: "hit.example.", QType: "A", Route: "cache", Proto: "dot", Dur: time.Second}
	line := LogLine(e)
	if !strings.Contains(line, "\x1b[38;5;10m") && !strings.Contains(line, "\x1b[92m") {
		t.Fatalf("line %q missing green color for hit", line)
	}
}

func TestLogLineErrIsRedAndFlagged(t *testing.T) {
	withColor(t)
	e := server.QueryLog{Name: "err.example.", QType: "A", Route: "default", Proto: "doh", Dur: time.Second, Err: true}
	line := LogLine(e)
	if !strings.Contains(line, "\x1b[38;5;9m") && !strings.Contains(line, "\x1b[91m") {
		t.Fatalf("line %q missing red color for err", line)
	}
	if !strings.Contains(stripANSI(line), "ERR") {
		t.Fatalf("line %q missing ERR flag", line)
	}
}

func TestLogLineCachedFlag(t *testing.T) {
	withColor(t)
	e := server.QueryLog{Name: "c.example.", QType: "A", Route: "default", Proto: "cache", Dur: time.Millisecond, CacheHit: true}
	line := stripANSI(LogLine(e))
	if !strings.Contains(line, "cached") {
		t.Fatalf("line %q missing cached flag", line)
	}
}

func TestDurLabel(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{0, "0ms"},
		{500 * time.Microsecond, "500us"},
		{5 * time.Millisecond, "5ms"},
		{1500 * time.Millisecond, "1.5s"},
	}
	for _, c := range cases {
		if got := durLabel(c.in); got != c.want {
			t.Errorf("durLabel(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestPlainLogLineNoANSI(t *testing.T) {
	e := server.QueryLog{Name: "p.example.", QType: "A", Route: "proxy", Proto: "doh", Dur: 5 * time.Millisecond}
	line := PlainLogLine(e)
	if strings.Contains(line, "\x1b[") {
		t.Fatalf("plain line %q contains ANSI escapes", line)
	}
	if !strings.Contains(line, "[proxy]") || !strings.Contains(line, "p.example.") {
		t.Fatalf("plain line %q missing parts", line)
	}
}

func TestViewEmptySnapshot(t *testing.T) {
	m := newModel(func() server.StatsSnapshot { return server.StatsSnapshot{} }, "test")
	v := m.View()
	if v == "" {
		t.Fatal("View should not be empty")
	}
	if !strings.Contains(v, "local-doh test") {
		t.Fatalf("View %q missing header", v)
	}
	if !strings.Contains(v, "(no queries yet)") {
		t.Fatalf("View %q missing empty-state line", v)
	}
	if !strings.Contains(v, "[q] quit") {
		t.Fatalf("View %q missing footer", v)
	}
}

func TestViewWithQueries(t *testing.T) {
	older := server.QueryLog{Time: time.Unix(100, 0), Name: "old.example.", QType: "A", Route: "proxy", Proto: "doh"}
	newer := server.QueryLog{Time: time.Unix(200, 0), Name: "new.example.", QType: "A", Route: "proxy", Proto: "doh"}
	m := newModel(func() server.StatsSnapshot {
		return server.StatsSnapshot{Total: 2, Hits: 2, LastQueries: []server.QueryLog{older, newer}}
	}, "v1")
	v := stripANSI(m.View())
	if !strings.Contains(v, "total 2 | hits 2") {
		t.Fatalf("View %q missing counters", v)
	}
	if strings.Index(v, "new.example.") > strings.Index(v, "old.example.") {
		t.Fatalf("View %q should list newest first", v)
	}
}
