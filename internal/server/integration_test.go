package server

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/miekg/dns"

	"local-doh/internal/tlsutil"
)

// testCert builds a tls.Config using the tlsutil
// package's self-signed certificate generation (the same
// path production uses).
func testCert(t *testing.T) *tls.Config {
	t.Helper()
	dir := t.TempDir()
	cert, err := tlsutil.Ensure(
		filepath.Join(dir, "c.crt"),
		filepath.Join(dir, "c.key"),
		[]string{"127.0.0.1", "localhost"},
	)
	if err != nil {
		t.Fatalf("tlsutil.Ensure: %v", err)
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}}
}

// startDoH serves DohHandler over a real TLS listener on
// 127.0.0.1:0 and returns the base URL plus an HTTP
// client configured to trust nothing (self-signed cert
// skipped).
func startDoH(t *testing.T, p *Pipeline) (baseURL string, client *http.Client) {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", testCert(t))
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	srv := &http.Server{Handler: DohHandler(p)}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	t.Cleanup(func() {
		if err := srv.Close(); err != nil {
			t.Errorf("http server close: %v", err)
		}
		// Serve must return after Close.
		if err := <-done; err != nil && err != http.ErrServerClosed {
			t.Errorf("serve: %v", err)
		}
	})
	return "https://" + ln.Addr().String(),
		&http.Client{
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // self-signed test cert
			},
			Timeout: 5 * time.Second,
		}
}

func TestDoHEndToEnd(t *testing.T) {
	p := testPipeline(t)
	base, client := startDoH(t, p)

	// RFC 8484 POST.
	m := new(dns.Msg)
	m.SetQuestion("proxy.example.", dns.TypeA)
	wire, err := m.Pack()
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Post(base+"/dns-query", "application/dns-message", bytes.NewReader(wire))
	if err != nil {
		t.Fatalf("POST /dns-query: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	got := new(dns.Msg)
	if err := got.Unpack(body); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if got.Rcode != dns.RcodeSuccess || len(got.Answer) == 0 {
		t.Fatalf("bad response: rcode=%d answers=%d", got.Rcode, len(got.Answer))
	}
	if len(got.Answer[0].(*dns.A).A.String()) == 0 {
		t.Fatal("empty A record")
	}

	// RFC 8484 GET with base64url parameter.
	url := base + "/dns-query?dns=" + base64.RawURLEncoding.EncodeToString(wire)
	getResp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET /dns-query: %v", err)
	}
	defer getResp.Body.Close()
	if getResp.StatusCode != 200 {
		t.Fatalf("GET status = %d, want 200", getResp.StatusCode)
	}

	// Google JSON endpoint over the same listener.
	jsonResp, err := client.Get(base + "/resolve?name=proxy.example&type=A")
	if err != nil {
		t.Fatalf("GET /resolve: %v", err)
	}
	defer jsonResp.Body.Close()
	if jsonResp.StatusCode != 200 {
		t.Fatalf("resolve status = %d, want 200", jsonResp.StatusCode)
	}
}

func TestDoTRoundTrip(t *testing.T) {
	p := testPipeline(t)
	srv, err := ListenDoT("127.0.0.1:0", p, testCert(t))
	if err != nil {
		t.Fatalf("listen dot: %v", err)
	}
	startServer(t, srv)

	client := &dns.Client{
		Net:     "tcp-tls",
		Timeout: 3 * time.Second,
		TLSConfig: &tls.Config{
			InsecureSkipVerify: true, // self-signed test cert
		},
	}
	resp := queryA(t, client, tcpAddr(t, srv), "proxy.example.")
	if resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("rcode = %d, want NOERROR", resp.Rcode)
	}
	if len(resp.Answer) == 0 {
		t.Fatal("no answers")
	}
	if a := resp.Answer[0].(*dns.A).A.String(); a != "9.9.9.9" {
		t.Fatalf("answer = %s, want 9.9.9.9", a)
	}
	snap := p.Stats().Snapshot()
	if len(snap.LastQueries) != 1 || snap.LastQueries[0].Proto != "dot" {
		t.Fatalf("proto not recorded as dot: %+v", snap.LastQueries)
	}
}

func TestUDPRoundTripOnRawPipeline(t *testing.T) {
	// UDP round-trip through a raw dns.Server wired to
	// DNSHandler directly (independent of ListenUDP).
	p := testPipeline(t)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: DNSHandler(p, "udp")}
	startServer(t, srv)

	client := &dns.Client{Net: "udp", Timeout: 3 * time.Second}
	resp := queryA(t, client, pc.LocalAddr().String(), "proxy.example.")
	if resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("rcode = %d, want NOERROR", resp.Rcode)
	}
	if len(resp.Answer) == 0 {
		t.Fatal("no answers")
	}
	if a := resp.Answer[0].(*dns.A).A.String(); a != "9.9.9.9" {
		t.Fatalf("answer = %s, want 9.9.9.9", a)
	}
	snap := p.Stats().Snapshot()
	if len(snap.LastQueries) != 1 || snap.LastQueries[0].Proto != "udp" {
		t.Fatalf("proto not recorded as udp: %+v", snap.LastQueries)
	}
}

func TestTCPRoundTripOnRawPipeline(t *testing.T) {
	// TCP round-trip through a raw dns.Server wired to
	// DNSHandler directly (independent of ListenTCP).
	p := testPipeline(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	srv := &dns.Server{Listener: ln, Handler: DNSHandler(p, "tcp")}
	startServer(t, srv)

	client := &dns.Client{Net: "tcp", Timeout: 3 * time.Second}
	resp := queryA(t, client, ln.Addr().String(), "proxy.example.")
	if resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("rcode = %d, want NOERROR", resp.Rcode)
	}
	if len(resp.Answer) == 0 {
		t.Fatal("no answers")
	}
	snap := p.Stats().Snapshot()
	if len(snap.LastQueries) != 1 || snap.LastQueries[0].Proto != "tcp" {
		t.Fatalf("proto not recorded as tcp: %+v", snap.LastQueries)
	}
}
