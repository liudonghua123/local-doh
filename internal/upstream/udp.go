package upstream

import (
	"context"
	"time"

	"github.com/miekg/dns"
)

// UDPUpstream queries a plain UDP DNS server.
type UDPUpstream struct {
	Addr    string
	Timeout time.Duration
}

func (u *UDPUpstream) String() string { return "udp:" + u.Addr }

func (u *UDPUpstream) Query(ctx context.Context, msg *dns.Msg) (*dns.Msg, error) {
	c := &dns.Client{Net: "udp", Timeout: u.Timeout}
	resp, _, err := c.ExchangeContext(ctx, msg, u.Addr)
	return resp, err
}

// QueryNet queries the same server over an explicit
// network ("udp" or "tcp"). It lets callers retry a
// truncated UDP answer over TCP without building a new
// upstream.
func (u *UDPUpstream) QueryNet(ctx context.Context, msg *dns.Msg, network string) (*dns.Msg, error) {
	c := &dns.Client{Net: network, Timeout: u.Timeout}
	resp, _, err := c.ExchangeContext(ctx, msg, u.Addr)
	return resp, err
}
