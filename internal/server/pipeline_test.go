package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"

	"local-doh/internal/cache"
	"local-doh/internal/config"
	"local-doh/internal/routing"
	"local-doh/internal/upstream"
)

type mockUp struct {
	rcode int
	delay time.Duration

	mu      sync.Mutex
	queries []string
	err     error
	trunc   bool // reply with Truncated=true
	tcpOK   bool // when truncated, serve full answer over QueryNet("tcp")
}

func (m *mockUp) Query(_ context.Context, msg *dns.Msg) (*dns.Msg, error) {
	if m.delay > 0 {
		time.Sleep(m.delay)
	}
	if m.err != nil {
		return nil, m.err
	}
	name := ""
	if len(msg.Question) > 0 {
		name = msg.Question[0].Name
	}
	// Guarded: handlers run concurrently, so tests that
	// serve queries in parallel race without the lock.
	m.mu.Lock()
	m.queries = append(m.queries, name)
	m.mu.Unlock()
	r := new(dns.Msg)
	r.SetReply(msg)
	r.Rcode = m.rcode
	rr, err := dns.NewRR(dns.Fqdn(name) + " 60 IN A 9.9.9.9")
	if err == nil {
		r.Answer = append(r.Answer, rr)
	}
	if m.trunc {
		r.Truncated = true
		r.Answer = nil
	}
	return r, nil
}

// QueryNet implements upstream.TCPRequerier so the
// TC-over-TCP requery path can be exercised with a mock.
func (m *mockUp) QueryNet(_ context.Context, msg *dns.Msg, network string) (*dns.Msg, error) {
	if network != "tcp" || !m.tcpOK {
		r := new(dns.Msg)
		r.SetRcode(msg, dns.RcodeServerFailure)
		return r, errors.New("mock: tcp not available")
	}
	name := ""
	if len(msg.Question) > 0 {
		name = msg.Question[0].Name
	}
	m.mu.Lock()
	m.queries = append(m.queries, name+"(tcp)")
	m.mu.Unlock()
	r := new(dns.Msg)
	r.SetReply(msg)
	r.Rcode = m.rcode
	rr, err := dns.NewRR(dns.Fqdn(name) + " 60 IN A 8.8.8.8")
	if err == nil {
		r.Answer = append(r.Answer, rr)
	}
	return r, nil
}

func (m *mockUp) String() string { return "mock" }

// recorded returns a snapshot of the queries received so far.
func (m *mockUp) recorded() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.queries...)
}

func newPipeline(t *testing.T, ups map[string]upstream.Upstream, def upstream.Upstream) *Pipeline {
	t.Helper()
	r, err := routing.NewRouter("default", []config.RouteConfig{
		{Name: "proxy", Patterns: []string{`^proxy\.example$`}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return NewPipeline(r, cache.New(64, 0), ups, def, NewStats())
}

func TestRouting(t *testing.T) {
	proxy, def := &mockUp{rcode: dns.RcodeSuccess}, &mockUp{rcode: dns.RcodeSuccess}
	p := newPipeline(t, map[string]upstream.Upstream{"proxy": proxy}, def)

	m := new(dns.Msg)
	m.SetQuestion("proxy.example.", dns.TypeA)
	resp := p.Handle(context.Background(), m)
	if resp == nil {
		t.Fatal("resp is nil")
	}
	if resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("rcode %d, want %d", resp.Rcode, dns.RcodeSuccess)
	}
	proxyGot, defGot := proxy.recorded(), def.recorded()
	if len(proxyGot) != 1 || proxyGot[0] != "proxy.example." {
		t.Fatalf("proxy queries = %v, want [proxy.example.]", proxyGot)
	}
	if len(defGot) != 0 {
		t.Fatalf("default queries = %v, want none", defGot)
	}

	m2 := new(dns.Msg)
	m2.SetQuestion("other.example.", dns.TypeA)
	resp2 := p.Handle(context.Background(), m2)
	if resp2 == nil {
		t.Fatal("resp2 is nil")
	}
	proxyGot, defGot = proxy.recorded(), def.recorded()
	if len(proxyGot) != 1 {
		t.Fatalf("proxy received %d queries, want 1", len(proxyGot))
	}
	if len(defGot) != 1 || defGot[0] != "other.example." {
		t.Fatalf("default queries = %v, want [other.example.]", defGot)
	}
}

func TestCacheHit(t *testing.T) {
	def := &mockUp{rcode: dns.RcodeSuccess}
	p := newPipeline(t, nil, def)
	m := new(dns.Msg)
	m.SetQuestion("cached.example.", dns.TypeA)
	m.Id = 12345 // set after SetQuestion, which resets Id
	p.Handle(context.Background(), m)
	resp := p.Handle(context.Background(), m) // should hit cache
	snap := p.stats.Snapshot()
	if snap.CacheHits != 1 {
		t.Fatalf("cache hits = %d, want 1", snap.CacheHits)
	}
	if len(def.recorded()) != 1 {
		t.Fatalf("upstream queries = %d, want 1", len(def.recorded()))
	}
	if resp.Id != 12345 {
		t.Fatalf("resp.Id = %d, want original 12345", resp.Id)
	}
	if len(resp.Answer) == 0 {
		t.Fatal("cache hit returned no answers")
	}
}

func TestUpstreamErrorReturnsServfail(t *testing.T) {
	def := &mockUp{err: errors.New("boom")}
	p := newPipeline(t, nil, def)
	m := new(dns.Msg)
	m.SetQuestion("error.example.", dns.TypeA)
	resp := p.Handle(context.Background(), m)
	if resp == nil {
		t.Fatal("resp is nil")
	}
	if resp.Rcode != dns.RcodeServerFailure {
		t.Fatalf("rcode = %d, want SERVFAIL (%d)", resp.Rcode, dns.RcodeServerFailure)
	}
	if resp.Id != m.Id {
		t.Fatalf("resp.Id = %d, want %d", resp.Id, m.Id)
	}
	snap := p.stats.Snapshot()
	if snap.Errors != 1 {
		t.Fatalf("errors = %d, want 1", snap.Errors)
	}
	if len(snap.LastQueries) != 1 || !snap.LastQueries[0].Err {
		t.Fatalf("last query not marked as error: %+v", snap.LastQueries)
	}
}

func TestProtoRecordedFromListener(t *testing.T) {
	def := &mockUp{rcode: dns.RcodeSuccess}
	p := newPipeline(t, nil, def)
	p.Proto = "doh"
	m := new(dns.Msg)
	m.SetQuestion("doh.example.", dns.TypeA)
	p.Handle(context.Background(), m)
	snap := p.stats.Snapshot()
	if len(snap.LastQueries) != 1 || snap.LastQueries[0].Proto != "doh" {
		t.Fatalf("proto = %+v, want \"doh\"", snap.LastQueries)
	}
}

func TestMatchedGroupWithoutUpstreamFallsBackToDefault(t *testing.T) {
	def := &mockUp{rcode: dns.RcodeSuccess}
	p := newPipeline(t, map[string]upstream.Upstream{}, def)
	m := new(dns.Msg)
	m.SetQuestion("proxy.example.", dns.TypeA)
	resp := p.Handle(context.Background(), m)
	if resp == nil || resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("unexpected resp: %+v", resp)
	}
	if len(def.recorded()) != 1 {
		t.Fatalf("default queries = %v, want 1", def.recorded())
	}
	snap := p.stats.Snapshot()
	if len(snap.LastQueries) != 1 || snap.LastQueries[0].Route != "default" {
		t.Fatalf("route = %+v, want \"default\"", snap.LastQueries)
	}
}

func TestTCRetriedOverTCPOnTCPPath(t *testing.T) {
	def := &mockUp{rcode: dns.RcodeSuccess, trunc: true, tcpOK: true}
	p := newPipeline(t, nil, def)
	m := new(dns.Msg)
	m.SetQuestion("tctcp.example.", dns.TypeA)

	// TCP listener path: truncated answer is re-queried over TCP.
	resp := p.handle(context.Background(), m, "tcp")
	if resp == nil || resp.Truncated {
		t.Fatalf("expected full TCP answer, got %+v", resp)
	}
	if len(resp.Answer) == 0 || resp.Answer[0].(*dns.A).A.String() != "8.8.8.8" {
		t.Fatalf("answer not from TCP requery: %+v", resp.Answer)
	}
	got := def.recorded()
	if len(got) != 2 || got[0] != "tctcp.example." || got[1] != "tctcp.example.(tcp)" {
		t.Fatalf("queries = %v, want udp then tcp", got)
	}

	// DoT listener path behaves the same.
	def2 := &mockUp{rcode: dns.RcodeSuccess, trunc: true, tcpOK: true}
	p2 := newPipeline(t, nil, def2)
	resp2 := p2.handle(context.Background(), m, "dot")
	if resp2 == nil || resp2.Truncated || len(resp2.Answer) == 0 {
		t.Fatalf("dot path: expected full answer, got %+v", resp2)
	}
}

func TestTCNotRetriedOnUDPPath(t *testing.T) {
	// The UDP listener keeps the truncated answer:
	// the client must retry over TCP itself.
	def := &mockUp{rcode: dns.RcodeSuccess, trunc: true, tcpOK: true}
	p := newPipeline(t, nil, def)
	m := new(dns.Msg)
	m.SetQuestion("tcudp.example.", dns.TypeA)
	resp := p.handle(context.Background(), m, "udp")
	if resp == nil || !resp.Truncated {
		t.Fatalf("expected truncated answer on udp path, got %+v", resp)
	}
	if len(def.recorded()) != 1 {
		t.Fatalf("queries = %v, want single udp query", def.recorded())
	}
}

func TestTCRequeryFailureKeepsTruncated(t *testing.T) {
	// If the TCP requery fails the original truncated
	// response is returned rather than nothing.
	def := &mockUp{rcode: dns.RcodeSuccess, trunc: true, tcpOK: false}
	p := newPipeline(t, nil, def)
	m := new(dns.Msg)
	m.SetQuestion("tcfail.example.", dns.TypeA)
	resp := p.handle(context.Background(), m, "tcp")
	if resp == nil || !resp.Truncated {
		t.Fatalf("expected truncated fallback, got %+v", resp)
	}
}

func TestTCNotCached(t *testing.T) {
	// A truncated upstream answer must not poison
	// the cache: a later query goes upstream again.
	def := &mockUp{rcode: dns.RcodeSuccess, trunc: true, tcpOK: true}
	p := newPipeline(t, nil, def)
	m := new(dns.Msg)
	m.SetQuestion("tccache.example.", dns.TypeA)
	p.handle(context.Background(), m, "udp")
	p.handle(context.Background(), m, "udp")
	if len(def.recorded()) != 2 {
		t.Fatalf("queries = %v, want 2 (TC answer not cached)", def.recorded())
	}
	snap := p.stats.Snapshot()
	if snap.CacheHits != 0 {
		t.Fatalf("cache hits = %d, want 0", snap.CacheHits)
	}
}

func TestNilMessageReturnsNil(t *testing.T) {
	p := newPipeline(t, nil, &mockUp{})
	if resp := p.Handle(context.Background(), nil); resp != nil {
		t.Fatalf("expected nil for nil msg, got %+v", resp)
	}
}

func TestStatsRecordAndSnapshot(t *testing.T) {
	s := NewStats()
	s.Record("example.com", dns.TypeA, "default", "udp", false, false, 5*time.Millisecond)
	s.Record("example.com", dns.TypeAAAA, "cache", "cache", true, true, time.Microsecond)
	s.IncError()

	snap := s.Snapshot()
	if snap.Total != 2 {
		t.Fatalf("total = %d, want 2", snap.Total)
	}
	if snap.CacheHits != 1 || snap.Misses != 1 {
		t.Fatalf("cacheHits=%d misses=%d, want 1/1", snap.CacheHits, snap.Misses)
	}
	if snap.Errors != 1 {
		t.Fatalf("errors = %d, want 1", snap.Errors)
	}
	if len(snap.LastQueries) != 2 {
		t.Fatalf("lastQueries len = %d, want 2", len(snap.LastQueries))
	}
	if snap.LastQueries[0].QType != "A" || snap.LastQueries[1].QType != "AAAA" {
		t.Fatalf("qtypes = %q, %q; want A, AAAA", snap.LastQueries[0].QType, snap.LastQueries[1].QType)
	}
	if snap.LastQueries[0].Proto != "udp" || snap.LastQueries[1].Proto != "cache" {
		t.Fatalf("protos = %q, %q", snap.LastQueries[0].Proto, snap.LastQueries[1].Proto)
	}
}

func TestStatsReset(t *testing.T) {
	s := NewStats()
	s.Record("a.com", dns.TypeA, "default", "udp", false, false, 0)
	s.Record("b.com", dns.TypeA, "default", "udp", false, false, 0)
	s.IncError()
	if snap := s.Snapshot(); snap.Total != 2 || len(snap.LastQueries) != 2 {
		t.Fatalf("pre-reset snapshot = %+v", snap)
	}

	s.Reset()
	snap := s.Snapshot()
	if snap.Total != 0 || snap.Hits != 0 || snap.Misses != 0 ||
		snap.CacheHits != 0 || snap.Errors != 0 {
		t.Fatalf("counters not zeroed: %+v", snap)
	}
	if len(snap.LastQueries) != 0 {
		t.Fatalf("lastQueries not cleared: %+v", snap.LastQueries)
	}

	// Recording continues normally after a reset.
	s.Record("c.com", dns.TypeA, "default", "udp", false, false, 0)
	snap = s.Snapshot()
	if snap.Total != 1 || len(snap.LastQueries) != 1 || snap.LastQueries[0].Name != "c.com" {
		t.Fatalf("post-reset snapshot = %+v", snap)
	}
}

func TestStatsLastQueriesCapped(t *testing.T) {
	s := NewStats()
	for i := 0; i < lastMax+10; i++ {
		s.Record("a.com", dns.TypeA, "default", "udp", false, false, 0)
	}
	snap := s.Snapshot()
	if len(snap.LastQueries) != lastMax {
		t.Fatalf("len(lastQueries) = %d, want %d", len(snap.LastQueries), lastMax)
	}
	if snap.Total != uint64(lastMax+10) {
		t.Fatalf("total = %d, want %d", snap.Total, lastMax+10)
	}
}
