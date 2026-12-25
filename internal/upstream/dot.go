package upstream

import (
	"context"
	"crypto/tls"
	"net"
	"time"

	"github.com/miekg/dns"
)

// DoTUpstream queries a DNS-over-TLS server.
type DoTUpstream struct {
	Addr    string
	Timeout time.Duration
}

func (u *DoTUpstream) String() string { return "dot:" + u.Addr }

func (u *DoTUpstream) Query(ctx context.Context, msg *dns.Msg) (*dns.Msg, error) {
	c := &dns.Client{
		Net:     "tcp-tls",
		Timeout: u.Timeout,
		TLSConfig: &tls.Config{
			ServerName: serverName(u.Addr),
			MinVersion: tls.VersionTLS12,
		},
	}
	resp, _, err := c.ExchangeContext(ctx, msg, u.Addr)
	return resp, err
}

// serverName extracts the TLS SNI host from a host:port address.
func serverName(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}
