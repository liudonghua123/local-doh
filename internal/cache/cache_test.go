package cache

import (
	"fmt"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func msgWithTTL(ttl uint32, qname string) *dns.Msg {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(qname), dns.TypeA)
	m.Response = true
	rr, _ := dns.NewRR(fmt.Sprintf("%s 10 IN A 1.2.3.4", dns.Fqdn(qname)))
	// override TTL
	rr.Header().Ttl = ttl
	m.Answer = append(m.Answer, rr)
	return m
}

func TestPutGet(t *testing.T) {
	c := New(16, 5)
	m := msgWithTTL(300, "a.example.")
	c.Put(m)
	got, ok := c.Get(Key(m))
	if !ok || got == nil || len(got.Answer) != 1 {
		t.Fatalf("cache hit failed: %v %+v", ok, got)
	}
}

func TestMinTTL(t *testing.T) {
	c := New(16, 5)
	m := msgWithTTL(1, "b.example.")
	c.Put(m)
	if _, ok := c.Get(Key(m)); !ok {
		t.Fatal("minTTL should lift TTL=1 to 5s, still fresh")
	}
}

func TestExpire(t *testing.T) {
	c := New(16, 0)
	m := msgWithTTL(1, "c.example.")
	c.Put(m)
	time.Sleep(1100 * time.Millisecond)
	if _, ok := c.Get(Key(m)); ok {
		t.Fatal("entry should expire after TTL")
	}
}

func TestNegativeNotCached(t *testing.T) {
	c := New(16, 5)
	m := new(dns.Msg)
	m.SetQuestion("nx.example.", dns.TypeA)
	m.Response = true
	m.Rcode = dns.RcodeNameError // no answers
	c.Put(m)
	// NXDOMAIN cached is fine, but with zero answers TTL is unknown -> use SOA MinTTL; simplest: skip caching rcode!=NOERROR
	if _, ok := c.Get(Key(m)); ok {
		t.Fatal("non-NOERROR responses should not be cached")
	}
}

func TestTruncatedNotCached(t *testing.T) {
	c := New(16, 5)
	m := msgWithTTL(300, "tc.example.")
	m.Truncated = true
	c.Put(m)
	if _, ok := c.Get(Key(m)); ok {
		t.Fatal("truncated responses must not be cached")
	}
}

func TestKeyDistinct(t *testing.T) {
	a := msgWithTTL(60, "x.example.")
	b := msgWithTTL(60, "x.example.")
	b.Question[0].Qtype = dns.TypeAAAA
	if Key(a) == Key(b) {
		t.Fatal("different qtype must hash differently")
	}
}
