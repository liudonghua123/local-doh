package server

import (
	"testing"
	"time"

	"github.com/miekg/dns"
)

// recv reads one entry from sub or fails after d.
func recv(t *testing.T, sub <-chan QueryLog, d time.Duration) QueryLog {
	t.Helper()
	select {
	case e := <-sub:
		return e
	case <-time.After(d):
		t.Fatalf("timed out waiting for query log entry")
		return QueryLog{}
	}
}

func TestSubscribeReplaysRecentAndPushesNew(t *testing.T) {
	s := NewStats()
	s.Record("a.example.", dns.TypeA, "default", "udp", true, false, time.Millisecond)
	s.Record("b.example.", dns.TypeAAAA, "proxy", "doh", true, false, 2*time.Millisecond)

	sub := s.Subscribe(10 * time.Millisecond)

	// The two pre-existing entries are replayed first.
	first := recv(t, sub, 2*time.Second)
	second := recv(t, sub, 2*time.Second)
	if first.Name != "a.example." || second.Name != "b.example." {
		t.Fatalf("replay order = %q, %q; want a.example., b.example.", first.Name, second.Name)
	}

	// Entries recorded after subscribing are pushed on the
	// next tick.
	s.Record("c.example.", dns.TypeA, "default", "udp", true, false, time.Millisecond)
	third := recv(t, sub, 2*time.Second)
	if third.Name != "c.example." {
		t.Fatalf("new entry = %q; want c.example.", third.Name)
	}
}

func TestSubscribeSurvivesTrimming(t *testing.T) {
	s := NewStats()
	for i := 0; i < lastMax+5; i++ {
		s.Record("old.example.", dns.TypeA, "default", "udp", true, false, time.Millisecond)
	}
	sub := s.Subscribe(5 * time.Millisecond)

	// Record more than the window holds before the
	// first tick: the cursor must clamp to the
	// oldest retained entry, so exactly lastMax
	// entries (all from the current window) arrive.
	for i := 0; i < lastMax+5; i++ {
		s.Record("new.example.", dns.TypeA, "default", "udp", true, false, time.Millisecond)
	}
	for i := 0; i < lastMax; i++ {
		select {
		case e := <-sub:
			if e.Name != "new.example." {
				t.Fatalf("entry %d = %q; want new.example.", i, e.Name)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("got %d entries, want %d", i, lastMax)
		}
	}

	// After trimming, newly recorded entries still
	// flow on later ticks.
	s.Record("after.example.", dns.TypeA, "default", "udp", true, false, time.Millisecond)
	select {
	case e := <-sub:
		if e.Name != "after.example." {
			t.Fatalf("post-trim entry = %q; want after.example.", e.Name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no post-trim entry")
	}
}
