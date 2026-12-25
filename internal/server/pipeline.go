package server

import (
	"context"
	"time"

	"github.com/miekg/dns"

	"local-doh/internal/cache"
	"local-doh/internal/routing"
	"local-doh/internal/upstream"
)

// Pipeline orchestrates routing, caching and upstream forwarding
// for a single DNS query.
type Pipeline struct {
	router *routing.Router
	cache  *cache.Cache
	ups    map[string]upstream.Upstream
	def    upstream.Upstream
	stats  *Stats

	// Proto is the listener protocol recorded in stats
	// (e.g. "doh", "dot", "udp", "tcp"). It defaults to "udp".
	// A single pipeline serves several listeners, so listeners
	// go through HandleWithProto (via DNSHandler) instead of
	// setting this directly; HandleWithProto swaps Proto for the
	// duration of one call. Cache hits are always recorded with
	// proto "cache".
	Proto string
}

func NewPipeline(r *routing.Router, c *cache.Cache, ups map[string]upstream.Upstream, def upstream.Upstream, st *Stats) *Pipeline {
	if st == nil {
		st = NewStats()
	}
	return &Pipeline{router: r, cache: c, ups: ups, def: def, stats: st}
}

// Stats returns the pipeline's statistics collector.
func (p *Pipeline) Stats() *Stats { return p.stats }

func (p *Pipeline) proto() string {
	if p.Proto == "" {
		return "udp"
	}
	return p.Proto
}

// Handle processes a DNS query and returns the response.
// It never returns an error: on failure it returns a SERVFAIL message.
// A nil input (or one without questions) returns nil.
func (p *Pipeline) Handle(ctx context.Context, msg *dns.Msg) *dns.Msg {
	if msg == nil || len(msg.Question) == 0 {
		return nil
	}
	start := time.Now()
	q := msg.Question[0]
	name := routing.NormalizeDomain(q.Name)

	if p.cache != nil {
		key := cache.Key(msg)
		if resp, ok := p.cache.Get(key); ok {
			// Preserve the original query ID and question section;
			// do NOT use SetReply on the cached copy (it would be safe
			// but unnecessary since the cached msg already has all sections).
			resp.Id = msg.Id
			if len(resp.Question) == 0 {
				resp.Question = msg.Question
			}
			p.stats.Record(name, q.Qtype, "cache", "cache", false, true, time.Since(start))
			return resp
		}
	}

	group, matched := p.router.Match(name)
	route := "default"
	up := p.def
	if matched {
		if u, exists := p.ups[group]; exists {
			route = group
			up = u
		}
	}

	resp, err := up.Query(ctx, msg)
	if err != nil || resp == nil {
		resp = new(dns.Msg)
		resp.SetRcode(msg, dns.RcodeServerFailure)
		p.stats.Record(name, q.Qtype, route, p.proto(), false, false, time.Since(start))
		p.stats.IncError()
		return resp
	}

	if p.cache != nil {
		p.cache.Put(resp)
	}
	p.stats.Record(name, q.Qtype, route, p.proto(), matched, false, time.Since(start))
	return resp
}

// HandleWithProto processes a query as if it arrived on the
// listener protocol proto ("udp", "tcp", "dot", "doh"),
// regardless of which listener is actually serving. It
// temporarily swaps Pipeline.Proto, so a single pipeline can
// back all four listeners while stats keep per-protocol
// attribution. Listener handlers (DNSHandler) use this;
// direct callers that don't care about proto keep using
// Handle.
func (p *Pipeline) HandleWithProto(ctx context.Context, msg *dns.Msg, proto string) *dns.Msg {
	if proto == "" {
		return p.Handle(ctx, msg)
	}
	saved := p.Proto
	p.Proto = proto
	defer func() { p.Proto = saved }()
	return p.Handle(ctx, msg)
}
