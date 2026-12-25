package ui

import (
	"fmt"
	"strings"
	"time"

	"local-doh/internal/server"
)

// nameWidth is the column width the qname is padded to.
const nameWidth = 28

// LogLine renders one colored query log line, suitable for both the
// TUI list and plain stdout. Format:
//
//	15:04:05 [doh] name (padded ~28) QTYPE  [route]  dur  flags
//
// The route tag is green for a matched route, gray for "default",
// and red when the entry is errored. Cache-served entries get a
// green "cached" flag; errored entries get a red "ERR".
func LogLine(e server.QueryLog) string {
	route := e.Route
	if route == "" {
		route = "default"
	}
	st := StyleMiss
	if route != "default" {
		st = StyleHit
	}
	if e.Err {
		st = StyleErr
	}

	flags := flagLabel(e)
	if flags != "" {
		flags = " " + flags
	}

	return fmt.Sprintf("%s %s %-*s %-6s %s %-7s%s",
		e.Time.Format("15:04:05"),
		StyleProto.Render("["+e.Proto+"]"),
		nameWidth, e.Name,
		e.QType,
		st.Render("["+route+"]"),
		durLabel(e.Dur),
		flags,
	)
}

// flagLabel returns the trailing annotation for an entry:
// "cached" for cache hits, "ERR" for errors, otherwise "".
func flagLabel(e server.QueryLog) string {
	switch {
	case e.Err:
		return StyleErr.Render("ERR")
	case e.CacheHit:
		return StyleCached.Render("cached")
	default:
		return ""
	}
}

// durLabel renders a duration in a compact human form.
func durLabel(d time.Duration) string {
	switch {
	case d <= 0:
		return "0ms"
	case d < time.Millisecond:
		return fmt.Sprintf("%dus", d.Microseconds())
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	default:
		return d.Round(time.Millisecond).String()
	}
}

// PlainLogLine renders a log line without any ANSI escapes, for
// output redirected to a file or non-color terminal.
func PlainLogLine(e server.QueryLog) string {
	route := e.Route
	if route == "" {
		route = "default"
	}
	flags := ""
	switch {
	case e.Err:
		flags = " ERR"
	case e.CacheHit:
		flags = " cached"
	}
	return fmt.Sprintf("%s [%s] %-*s %-6s [%s] %-7s%s",
		e.Time.Format("15:04:05"),
		e.Proto,
		nameWidth, e.Name,
		e.QType,
		route,
		durLabel(e.Dur),
		flags,
	)
}

// PrintColoredSnapshot writes the current counters and recent
// queries as colored text to stdout. Used when the TUI is not
// available (non-terminal output).
func PrintColoredSnapshot(s server.StatsSnapshot) {
	fmt.Println(StyleHeader.Render(fmt.Sprintf("local-doh stats — total %d | hits %d | misses %d | cache %d | errors %d",
		s.Total, s.Hits, s.Misses, s.CacheHits, s.Errors)))
	for i := len(s.LastQueries) - 1; i >= 0; i-- {
		fmt.Println(LogLine(s.LastQueries[i]))
	}
}

// stripANSI removes ANSI escape sequences, exposing the plain text.
// Used by tests to assert on content regardless of color profile.
func stripANSI(s string) string {
	var b strings.Builder
	inEscape := false
	for _, r := range s {
		switch {
		case inEscape:
			if r == 'm' {
				inEscape = false
			}
		case r == '\x1b':
			inEscape = true
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
