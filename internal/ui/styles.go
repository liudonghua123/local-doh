// Package ui renders colored query logs and the Bubble Tea TUI
// dashboard for local-doh.
package ui

import "github.com/charmbracelet/lipgloss"

// ANSI color codes used across log lines and the TUI.
const (
	colorHit   = "10" // bright green
	colorMiss  = "8"  // gray
	colorErr   = "9"  // bright red
	colorProto = "6"  // cyan
)

var (
	// StyleHit colors a matched route tag (green).
	StyleHit = lipgloss.NewStyle().Foreground(lipgloss.Color(colorHit))
	// StyleMiss colors an unmatched ("default") route tag (gray).
	StyleMiss = lipgloss.NewStyle().Foreground(lipgloss.Color(colorMiss))
	// StyleErr colors error output (red).
	StyleErr = lipgloss.NewStyle().Foreground(lipgloss.Color(colorErr))
	// StyleProto colors the protocol tag (cyan).
	StyleProto = lipgloss.NewStyle().Foreground(lipgloss.Color(colorProto))
	// StyleHeader renders bold headings (TUI header, section titles).
	StyleHeader = lipgloss.NewStyle().Bold(true)
	// StyleCached colors the "cached" flag (green).
	StyleCached = lipgloss.NewStyle().Foreground(lipgloss.Color(colorHit))
)
