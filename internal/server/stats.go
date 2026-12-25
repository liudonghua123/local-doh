package server

import (
	"sync"
	"time"

	"github.com/miekg/dns"
)

// QueryLog is a single recorded query.
type QueryLog struct {
	Time     time.Time
	Name     string
	QType    string
	Route    string
	Proto    string
	CacheHit bool
	Dur      time.Duration
	Err      bool
}

// StatsSnapshot is a consistent view of the statistics counters.
type StatsSnapshot struct {
	Total, Hits, Misses, CacheHits, Errors uint64
	LastQueries                            []QueryLog
}

// Stats collects per-query statistics in a concurrency-safe manner.
type Stats struct {
	mu                                     sync.Mutex
	total, hits, misses, cacheHits, errors uint64
	last                                   []QueryLog
}

// lastMax is the maximum number of recent queries retained.
const lastMax = 20

func NewStats() *Stats { return &Stats{} }

// Record logs one query. name is the normalized qname, qtype the raw
// query type, route the resolved route group ("default" or "cache"),
// proto the listener protocol (doh/dot/udp/tcp, or "cache" for
// cache-served answers), hit whether a routing rule matched,
// cacheHit whether the answer came from the cache, and dur the
// total handling duration.
func (s *Stats) Record(name string, qtype uint16, route, proto string, hit, cacheHit bool, dur time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total++
	switch {
	case cacheHit:
		s.cacheHits++
	case hit:
		s.hits++
	default:
		s.misses++
	}
	q := QueryLog{
		Time:     time.Now(),
		Name:     name,
		QType:    dns.Type(qtype).String(),
		Route:    route,
		Proto:    proto,
		CacheHit: cacheHit,
		Dur:      dur,
	}
	s.last = append(s.last, q)
	if len(s.last) > lastMax {
		s.last = s.last[len(s.last)-lastMax:]
	}
}

// IncError counts an upstream failure and marks the most
// recently recorded query (if any) as errored.
func (s *Stats) IncError() {
	s.mu.Lock()
	s.errors++
	if n := len(s.last); n > 0 {
		s.last[n-1].Err = true
	}
	s.mu.Unlock()
}

// Snapshot returns a copy of the current counters.
func (s *Stats) Snapshot() StatsSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return StatsSnapshot{
		Total:       s.total,
		Hits:        s.hits,
		Misses:      s.misses,
		CacheHits:   s.cacheHits,
		Errors:      s.errors,
		LastQueries: append([]QueryLog(nil), s.last...),
	}
}
