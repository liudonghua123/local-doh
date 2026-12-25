package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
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
	m := newModel(Options{Version: "test"})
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
	if !strings.Contains(v, "[c] clear stats") {
		t.Fatalf("View %q missing clear-stats hint", v)
	}
}

func TestViewWithQueries(t *testing.T) {
	older := server.QueryLog{Time: time.Unix(100, 0), Name: "old.example.", QType: "A", Route: "proxy", Proto: "doh"}
	newer := server.QueryLog{Time: time.Unix(200, 0), Name: "new.example.", QType: "A", Route: "proxy", Proto: "doh"}
	m := newModel(Options{
		Version: "v1",
		GetStats: func() server.StatsSnapshot {
			return server.StatsSnapshot{Total: 2, Hits: 2, LastQueries: []server.QueryLog{older, newer}}
		},
	})
	v := stripANSI(m.View())
	if !strings.Contains(v, "total 2") {
		t.Fatalf("View %q missing counters", v)
	}
	if !strings.Contains(v, "hits/misses  2/0") {
		t.Fatalf("View %q missing hits/misses line", v)
	}
	if strings.Index(v, "new.example.") > strings.Index(v, "old.example.") {
		t.Fatalf("View %q should list newest first", v)
	}
}

func TestViewListenersAndRates(t *testing.T) {
	m := newModel(Options{
		Version: "v1",
		GetStats: func() server.StatsSnapshot {
			return server.StatsSnapshot{Total: 10, Hits: 6, Misses: 2, CacheHits: 2}
		},
		Listeners: []Listener{
			{Proto: "doh", Addr: ":443"},
			{Proto: "udp", Addr: ":53"},
		},
	})
	v := stripANSI(m.View())
	if !strings.Contains(v, "listeners") {
		t.Fatalf("View %q missing listeners panel", v)
	}
	if !strings.Contains(v, "doh  :443  up") {
		t.Fatalf("View %q missing doh listener line", v)
	}
	if !strings.Contains(v, "udp  :53  up") {
		t.Fatalf("View %q missing udp listener line", v)
	}
	// hit rate: 6/8 = 75%; cache rate: 2/10 = 20%
	if !strings.Contains(v, "75%") {
		t.Fatalf("View %q missing hit rate percent", v)
	}
	if !strings.Contains(v, "20%") {
		t.Fatalf("View %q missing cache rate percent", v)
	}
}

func TestRatioBar(t *testing.T) {
	cases := []struct {
		count, total, width uint64
		want                string
	}{
		{0, 10, 4, "----"},
		{10, 10, 4, "####"},
		{5, 10, 4, "##--"},
		{1, 100, 4, "#---"}, // at least one '#'
		{7, 0, 4, "----"},   // total 0
		{7, 7, 4, "####"},   // count == total
	}
	for _, c := range cases {
		if got := ratioBar(c.count, c.total, c.width); got != c.want {
			t.Errorf("ratioBar(%d,%d,%d) = %q, want %q", c.count, c.total, c.width, got, c.want)
		}
	}
}

func TestUpdateQPSFromTick(t *testing.T) {
	total := uint64(5)
	m := newModel(Options{GetStats: func() server.StatsSnapshot {
		return server.StatsSnapshot{Total: total}
	}})
	m.total = 2
	updated, _ := m.Update(tickMsg(time.Now()))
	nm := updated.(model)
	if nm.qps != 3 {
		t.Fatalf("qps = %v, want 3", nm.qps)
	}
	if nm.total != 5 {
		t.Fatalf("total = %d, want 5", nm.total)
	}
}

func TestUpdateQPSAfterReset(t *testing.T) {
	// Total dropped between ticks (stats were reset):
	// qps must not go negative.
	total := uint64(1)
	m := newModel(Options{GetStats: func() server.StatsSnapshot {
		return server.StatsSnapshot{Total: total}
	}})
	m.total = 8
	updated, _ := m.Update(tickMsg(time.Now()))
	if nm := updated.(model); nm.qps != 0 {
		t.Fatalf("qps = %v, want 0 after reset", nm.qps)
	}
}

func TestUpdateKeyCResets(t *testing.T) {
	reset := false
	m := newModel(Options{
		ResetStats: func() { reset = true },
	})
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
	if !reset {
		t.Fatal("`c` did not call ResetStats")
	}
	if nm := updated.(model); nm.total != 0 || nm.qps != 0 {
		t.Fatalf("model counters not reset: %+v", nm)
	}

	// Nil ResetStats must not panic.
	m2 := newModel(Options{})
	_, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'c'}})
}
