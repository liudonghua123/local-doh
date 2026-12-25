package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"local-doh/internal/server"
)

// tickInterval is how often the dashboard refreshes.
const tickInterval = time.Second

// tickMsg drives the periodic refresh of the dashboard.
type tickMsg time.Time

// Options carries the dashboard's data sources.
// getStats returns the current snapshot; resetStats
// zeroes the statistics (bound to the `c` key);
// listeners describes the bound addresses shown in
// the status panel.
type Options struct {
	GetStats   func() server.StatsSnapshot
	ResetStats func()
	Version    string
	Listeners  []Listener
}

// Listener is one serving listener line in the
// status panel.
type Listener struct {
	Proto string // doh / dot / udp / tcp
	Addr  string
}

// model is the Bubble Tea model for the dashboard.
type model struct {
	opts  Options
	total uint64 // previous Total, for the QPS delta
	qps   float64
}

// newModel builds a dashboard model (separated from RunTUI
// so the model logic can be tested without a terminal).
func newModel(opts Options) model {
	return model{opts: opts}
}

// RunTUI runs the dashboard in the alternate screen buffer.
// It refreshes once per second and quits on q / ctrl+c;
// `c` clears the statistics.
func RunTUI(opts Options) error {
	m := newModel(opts)
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

// Init schedules the first refresh tick.
func (m model) Init() tea.Cmd {
	return tea.Tick(tickInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Update handles key presses and refresh ticks.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "c":
			if m.opts.ResetStats != nil {
				m.opts.ResetStats()
			}
			m.total, m.qps = 0, 0
			return m, nil
		}
	case tickMsg:
		nm := m
		if s := nm.stats(); s.Total >= nm.total {
			nm.qps = float64(s.Total-nm.total) / tickInterval.Seconds()
		} else {
			// Stats were reset between ticks.
			nm.qps = 0
		}
		nm.total = nm.stats().Total
		return nm, tea.Tick(tickInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
	}
	return m, nil
}

// stats returns the current snapshot (zero value
// when no source is wired, e.g. in tests).
func (m model) stats() server.StatsSnapshot {
	if m.opts.GetStats == nil {
		return server.StatsSnapshot{}
	}
	return m.opts.GetStats()
}

// ratioBar renders count/total as an ASCII bar of
// '#' and '-' with the given width.
func ratioBar(count, total, width uint64) string {
	if width < 1 {
		width = 1
	}
	if total == 0 || count == 0 {
		return strings.Repeat("-", int(width))
	}
	if count > total {
		count = total
	}
	filled := count * width / total
	if filled < 1 {
		filled = 1
	}
	if filled > width {
		filled = width
	}
	return strings.Repeat("#", int(filled)) + strings.Repeat("-", int(width-filled))
}

// View renders the dashboard: header, listener status,
// counters with QPS and hit/miss bars, recent queries
// (newest first), and the footer.
func (m model) View() string {
	s := m.stats()

	var b strings.Builder
	b.WriteString(StyleHeader.Render("local-doh " + m.opts.Version))
	b.WriteString("\n\n")

	if len(m.opts.Listeners) > 0 {
		b.WriteString(StyleHeader.Render("listeners"))
		b.WriteString("\n")
		for _, l := range m.opts.Listeners {
			b.WriteString(fmt.Sprintf("  %-4s %s  up\n", l.Proto, l.Addr))
		}
		b.WriteString("\n")
	}

	hitRate, cacheRate := 0.0, 0.0
	answered := s.Hits + s.Misses
	if answered > 0 {
		hitRate = float64(s.Hits) / float64(answered) * 100
	}
	if s.Total > 0 {
		cacheRate = float64(s.CacheHits) / float64(s.Total) * 100
	}

	b.WriteString(fmt.Sprintf("total %d | qps %.1f | errors %d\n",
		s.Total, m.qps, s.Errors))
	b.WriteString(fmt.Sprintf("hits/misses  %d/%d  [%s]  %.0f%%\n",
		s.Hits, s.Misses, ratioBar(s.Hits, answered, 20), hitRate))
	b.WriteString(fmt.Sprintf("cache hits   %d  [%s]  %.0f%%\n",
		s.CacheHits, ratioBar(s.CacheHits, s.Total, 20), cacheRate))
	b.WriteString("\n")

	b.WriteString(StyleHeader.Render("recent queries"))
	b.WriteString("\n")
	if len(s.LastQueries) == 0 {
		b.WriteString("(no queries yet)\n")
	}
	for i := len(s.LastQueries) - 1; i >= 0; i-- {
		b.WriteString(LogLine(s.LastQueries[i]))
		b.WriteString("\n")
	}
	b.WriteString("\n[c] clear stats  [q] quit\n")
	return b.String()
}
