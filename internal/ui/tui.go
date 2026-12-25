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

// model is the Bubble Tea model for the dashboard.
type model struct {
	stats   func() server.StatsSnapshot
	version string
}

// newModel builds a dashboard model (separated from RunTUI
// so the model logic can be tested without a terminal).
func newModel(getStats func() server.StatsSnapshot, version string) model {
	return model{stats: getStats, version: version}
}

// RunTUI runs the dashboard in the alternate screen buffer.
// It refreshes once per second and quits on q / ctrl+c.
func RunTUI(getStats func() server.StatsSnapshot, version string) error {
	m := newModel(getStats, version)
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
		}
	case tickMsg:
		return m, tea.Tick(tickInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
	}
	return m, nil
}

// View renders the dashboard: header, counters, recent
// queries (newest first), and the footer.
func (m model) View() string {
	var s server.StatsSnapshot
	if m.stats != nil {
		s = m.stats()
	}

	var b strings.Builder
	b.WriteString(StyleHeader.Render("local-doh " + m.version))
	b.WriteString("\n\n")
	b.WriteString(fmt.Sprintf("total %d | hits %d | misses %d | cache %d | errors %d\n\n",
		s.Total, s.Hits, s.Misses, s.CacheHits, s.Errors))
	b.WriteString(StyleHeader.Render("recent queries"))
	b.WriteString("\n")
	if len(s.LastQueries) == 0 {
		b.WriteString("(no queries yet)\n")
	}
	for i := len(s.LastQueries) - 1; i >= 0; i-- {
		b.WriteString(LogLine(s.LastQueries[i]))
		b.WriteString("\n")
	}
	b.WriteString("\n[q] quit\n")
	return b.String()
}
