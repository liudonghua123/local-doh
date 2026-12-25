package server

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"time"

	"github.com/miekg/dns"

	"local-doh/internal/cache"
	"local-doh/internal/config"
	"local-doh/internal/routing"
	"local-doh/internal/upstream"
)

// upstreamTimeout is the per-query upstream timeout used by
// pipelines built from configuration.
const upstreamTimeout = 2 * time.Second

// queryTimeout bounds a single client query handled by a listener.
const queryTimeout = 5 * time.Second

// defaultCacheSize is used when caching is enabled but no
// size is configured.
const defaultCacheSize = 4096

// BuildPipeline assembles the routing table, upstream groups,
// cache and pipeline from configuration. It is the wiring
// point between the config layer and the serving pipeline.
//
// Cache decision: when cfg.Cache.Enabled is false the pipeline
// is given a nil cache; Pipeline.Handle skips a nil cache. This
// keeps NewPipeline's signature untouched and avoids contorting
// cache.Cache into a disabled mode.
func BuildPipeline(cfg *config.Config) (*Pipeline, error) {
	if cfg == nil {
		return nil, fmt.Errorf("server: nil config")
	}

	routes := cfg.Routes
	if len(routes) == 0 {
		routes = routing.DefaultRoutes()
	}
	router, err := routing.NewRouter("", routes)
	if err != nil {
		return nil, fmt.Errorf("server: routes: %w", err)
	}

	ups := make(map[string]upstream.Upstream, len(cfg.Upstreams.Groups))
	for name, raw := range cfg.Upstreams.Groups {
		u, err := upstream.New(raw, upstreamTimeout)
		if err != nil {
			return nil, fmt.Errorf("server: upstream group %q: %w", name, err)
		}
		ups[name] = u
	}

	def, err := upstream.New(cfg.Upstreams.Default, upstreamTimeout)
	if err != nil {
		return nil, fmt.Errorf("server: default upstream: %w", err)
	}

	var c *cache.Cache
	if cfg.Cache.Enabled {
		size := cfg.Cache.Size
		if size <= 0 {
			size = defaultCacheSize
		}
		c = cache.New(size, cfg.Cache.MinTTL)
	}

	return NewPipeline(router, c, ups, def, NewStats()), nil
}

// DNSHandler wraps Pipeline.Handle into a dns.Handler labeled
// with the given protocol ("udp", "tcp", "dot", "doh"). Because a
// single Pipeline serves several listeners but Pipeline.Proto is
// a single string field, the handler sets p.Proto around each
// invocation via HandleWithProto. A nil Handle result is
// answered with SERVFAIL and the query ID is always echoed back.
func DNSHandler(p *Pipeline, proto string) dns.HandlerFunc {
	return func(w dns.ResponseWriter, r *dns.Msg) {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()

		resp := p.HandleWithProto(ctx, r, proto)
		if resp == nil {
			resp = new(dns.Msg)
			resp.SetRcode(r, dns.RcodeServerFailure)
		}
		resp.Id = r.Id
		_ = w.WriteMsg(resp)
	}
}

// ListenUDP binds a UDP DNS server on addr backed by p. The
// socket is opened eagerly so bind errors surface here instead
// of at serve time. The returned server is bound but not
// serving: main (Task 11) calls ActivateAndServe — typically in a
// goroutine — and later Shutdown. With an ":0" address the
// actual port is available via srv.PacketConn.LocalAddr().
func ListenUDP(addr string, p *Pipeline) (*dns.Server, error) {
	return listen(addr, "udp", p)
}

// ListenTCP binds a TCP DNS server on addr backed by p. Same
// bind-now / ActivateAndServe-later contract as ListenUDP; the
// bound address is available via srv.Listener.Addr().
func ListenTCP(addr string, p *Pipeline) (*dns.Server, error) {
	return listen(addr, "tcp", p)
}

// ListenDoT binds a DNS-over-TLS server on addr backed by p.
// tlsConfig must carry at least one certificate (or a
// GetCertificate hook); it is a parameter here because
// certificate loading belongs to the TLS task. The net.Listener
// is TLS-wrapped at bind time: dns.Server.ActivateAndServe
// serves a pre-set Listener as-is and does not apply
// srv.TLSConfig itself.
func ListenDoT(addr string, p *Pipeline, tlsConfig *tls.Config) (*dns.Server, error) {
	if tlsConfig == nil || (len(tlsConfig.Certificates) == 0 && tlsConfig.GetCertificate == nil) {
		return nil, fmt.Errorf("server: ListenDoT requires a TLS config with a certificate")
	}
	s, err := listen(addr, "tcp-tls", p)
	if err != nil {
		return nil, err
	}
	s.TLSConfig = tlsConfig
	s.Listener = tls.NewListener(s.Listener, tlsConfig)
	return s, nil
}

// listen is the shared bind step for the three DNS
// transports. It opens the socket up front and stores it on
// the server for the later ActivateAndServe call from main.
func listen(addr, network string, p *Pipeline) (*dns.Server, error) {
	s := &dns.Server{
		Addr:    addr,
		Net:     network,
		Handler: DNSHandler(p, protoOf(network)),
	}
	switch network {
	case "udp":
		pc, err := net.ListenPacket("udp", addr)
		if err != nil {
			return nil, fmt.Errorf("server: udp listen %s: %w", addr, err)
		}
		s.PacketConn = pc
	case "tcp", "tcp-tls":
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("server: %s listen %s: %w", network, addr, err)
		}
		s.Listener = l
	default:
		return nil, fmt.Errorf("server: unsupported network %q", network)
	}
	return s, nil
}

// protoOf maps a dns.Server network to the stats protocol label.
func protoOf(network string) string {
	switch network {
	case "tcp-tls":
		return "dot"
	case "tcp":
		return "tcp"
	default:
		return "udp"
	}
}
