package upstream

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestNewSchemeDispatch(t *testing.T) {
	cases := map[string]string{
		"udp://114.114.114.114:53":     "*upstream.UDPUpstream",
		"udp://114.114.114.114":        "*upstream.UDPUpstream",
		"dot://dns.google":             "*upstream.DoTUpstream",
		"dot://1.1.1.1:853":            "*upstream.DoTUpstream",
		"https://dns.google/dns-query": "*upstream.DoHUpstream",
	}
	for raw, want := range cases {
		u, err := New(raw, 2*time.Second)
		if err != nil {
			t.Fatalf("New(%q): %v", raw, err)
		}
		if got := reflect.TypeOf(u).String(); got != want {
			t.Errorf("New(%q) type = %s, want %s", raw, got, want)
		}
	}
	if _, err := New("foo://bar", time.Second); err == nil {
		t.Error("unknown scheme should error")
	}
}

func TestUDPQuery(t *testing.T) {
	u, err := New("udp://114.114.114.114:53", 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	m := new(dns.Msg)
	m.SetQuestion("baidu.com.", dns.TypeA)
	resp, err := u.Query(context.Background(), m)
	if err != nil {
		t.Skipf("network unavailable: %v", err)
	}
	if resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("rcode = %d", resp.Rcode)
	}
}
