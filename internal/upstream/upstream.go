// Package upstream abstracts DNS upstream resolvers.
package upstream

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// Upstream resolves DNS messages.
type Upstream interface {
	Query(ctx context.Context, msg *dns.Msg) (*dns.Msg, error)
	String() string
}

// TCPRequerier is implemented by upstreams that can
// re-query over TCP. Callers use it to retry a
// truncated answer over TCP on the TCP listener path.
type TCPRequerier interface {
	QueryNet(ctx context.Context, msg *dns.Msg, network string) (*dns.Msg, error)
}

// New builds an Upstream from a URL: udp://host[:53], dot://host[:853], https://...
func New(rawURL string, timeout time.Duration) (Upstream, error) {
	switch {
	case strings.HasPrefix(rawURL, "udp://"):
		addr := strings.TrimPrefix(rawURL, "udp://")
		if !strings.Contains(addr, ":") {
			addr += ":53"
		}
		return &UDPUpstream{Addr: addr, Timeout: timeout}, nil
	case strings.HasPrefix(rawURL, "dot://"):
		addr := strings.TrimPrefix(rawURL, "dot://")
		if !strings.Contains(addr, ":") {
			addr += ":853"
		}
		return &DoTUpstream{Addr: addr, Timeout: timeout}, nil
	case strings.HasPrefix(rawURL, "https://"):
		return &DoHUpstream{URL: rawURL, Client: &http.Client{Timeout: timeout}}, nil
	default:
		return nil, fmt.Errorf("upstream: unsupported scheme in %q (use udp://, dot://, https://)", rawURL)
	}
}
