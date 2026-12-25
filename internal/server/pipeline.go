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

	// Proto is the default listener protocol recorded in
	// stats (e.g. "doh", "dot", "udp", "tcp") for queries
	// that go through Handle. It defaults to "udp" and is
	// meant to be set once at construction time, not
	// per query: listener handlers pass their protocol
	// explicitly via the internal handle path (DNSHandler)
	// instead of mutating this field, which avoids a
	// concurrent write race on a shared pipeline. Cache
	// hits are always recorded with proto "cache".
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
// The protocol recorded in stats is Pipeline.Proto ("udp" when
// unset); listeners that need per-request attribution call
// DNSHandler, which threads the protocol explicitly.
func (p *Pipeline) Handle(ctx context.Context, msg *dns.Msg) *dns.Msg {
	return p.handle(ctx, msg, p.proto())
}

// handle is the real query path. proto is the listener
// protocol label recorded in stats ("udp", "tcp", "dot",
// "doh", or "cache" for cache-served answers); passing it as
// a parameter keeps the shared Pipeline free of per-query
// mutation. On the "tcp" and "dot" paths a truncated
// upstream answer is re-queried over TCP first.
func (p *Pipeline) handle(ctx context.Context, msg *dns.Msg, proto string) *dns.Msg {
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
		p.stats.Record(name, q.Qtype, route, proto, false, false, time.Since(start))
		p.stats.IncError()
		return resp
	}

	// On the TCP-family listener paths a truncated
	// answer is useless to the client: re-ask the
	// same upstream over TCP (see requeryOverTCP).
	if proto == "tcp" || proto == "dot" {
		resp = p.requeryOverTCP(ctx, msg, resp, up)
	}

	if p.cache != nil {
		p.cache.Put(resp)
	}
	p.stats.Record(name, q.Qtype, route, proto, matched, false, time.Since(start))
	return resp
}

// requeryOverTCP retries msg against up over TCP when
// resp came back truncated. A UDP upstream cannot
// return the full answer over UDP (RFC 7766 §4.2.1),
// so the TCP-family listener paths (tcp, dot) call
// this before handing the response to the client.
// Any requery failure keeps the original truncated
// response. The result is never re-cached: the
// original truncated answer was not, and the retry
// path deliberately leaves caching to the normal
// query flow.
func (p *Pipeline) requeryOverTCP(ctx context.Context, msg, resp *dns.Msg, up upstream.Upstream) *dns.Msg {
	if !resp.Truncated {
		return resp
	}
	rq, ok := up.(upstream.TCPRequerier)
	if !ok {
		return resp
	}
	full, err := rq.QueryNet(ctx, msg, "tcp")
	if err != nil || full == nil {
		return resp
	}
	return full
}
