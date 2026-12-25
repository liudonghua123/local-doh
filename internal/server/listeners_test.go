package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"

	"local-doh/internal/config"
	"local-doh/internal/routing"
	"local-doh/internal/upstream"
)

// startServer binds and serves srv in the background,
// stopping it when the test ends.
func startServer(t *testing.T, srv *dns.Server) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- srv.ActivateAndServe() }()
	t.Cleanup(func() {
		if err := srv.Shutdown(); err != nil {
			t.Errorf("shutdown: %v", err)
		}
		// ActivateAndServe must return after shutdown.
		if err := <-done; err != nil {
			t.Errorf("activateAndServe: %v", err)
		}
	})
	// No wait needed: the socket is already bound by
	// Listen*, so connections succeed immediately; the
	// client just retries at the transport level if the
	// first datagram lands before ActivateAndServe pulls
	// it (udp is datagram-buffered by the OS).
}

func udpAddr(t *testing.T, srv *dns.Server) string {
	t.Helper()
	return srv.PacketConn.LocalAddr().String()
}

func tcpAddr(t *testing.T, srv *dns.Server) string {
	t.Helper()
	return srv.Listener.Addr().String()
}

func queryA(t *testing.T, client *dns.Client, addr, name string) *dns.Msg {
	t.Helper()
	m := new(dns.Msg)
	m.SetQuestion(name, dns.TypeA)
	resp, _, err := client.Exchange(m, addr)
	if err != nil {
		t.Fatalf("exchange %s via %s: %v", name, addr, err)
	}
	return resp
}

func TestListenUDPRoundTrip(t *testing.T) {
	p := newPipeline(t, nil, &mockUp{rcode: dns.RcodeSuccess})
	srv, err := ListenUDP("127.0.0.1:0", p)
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	startServer(t, srv)

	client := &dns.Client{Net: "udp", Timeout: 2 * time.Second}
	resp := queryA(t, client, udpAddr(t, srv), "round.example.")
	if resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("rcode = %d, want NOERROR", resp.Rcode)
	}
	if len(resp.Answer) == 0 {
		t.Fatal("no answers")
	}
	snap := p.Stats().Snapshot()
	if snap.Total != 1 {
		t.Fatalf("total = %d, want 1", snap.Total)
	}
	if len(snap.LastQueries) != 1 || snap.LastQueries[0].Proto != "udp" {
		t.Fatalf("proto not recorded as udp: %+v", snap.LastQueries)
	}
}

func TestListenTCPRoundTrip(t *testing.T) {
	p := newPipeline(t, nil, &mockUp{rcode: dns.RcodeSuccess})
	srv, err := ListenTCP("127.0.0.1:0", p)
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	startServer(t, srv)

	client := &dns.Client{Net: "tcp", Timeout: 2 * time.Second}
	resp := queryA(t, client, tcpAddr(t, srv), "roundtcp.example.")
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

func TestListenDoTRoundTrip(t *testing.T) {
	p := newPipeline(t, nil, &mockUp{rcode: dns.RcodeSuccess})
	srv, err := ListenDoT("127.0.0.1:0", p, testTLSConfig(t))
	if err != nil {
		t.Fatalf("listen dot: %v", err)
	}
	startServer(t, srv)

	client := &dns.Client{
		Net:     "tcp-tls",
		Timeout: 2 * time.Second,
		TLSConfig: &tls.Config{
			InsecureSkipVerify: true, // self-signed test cert
		},
	}
	resp := queryA(t, client, tcpAddr(t, srv), "rounddot.example.")
	if resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("rcode = %d, want NOERROR", resp.Rcode)
	}
	if len(resp.Answer) == 0 {
		t.Fatal("no answers")
	}
	snap := p.Stats().Snapshot()
	if len(snap.LastQueries) != 1 || snap.LastQueries[0].Proto != "dot" {
		t.Fatalf("proto not recorded as dot: %+v", snap.LastQueries)
	}
}

func TestListenDoTRequiresTLSConfig(t *testing.T) {
	p := newPipeline(t, nil, &mockUp{})
	if _, err := ListenDoT("127.0.0.1:0", p, nil); err == nil {
		t.Fatal("expected error for nil TLS config")
	}
	if _, err := ListenDoT("127.0.0.1:0", p, &tls.Config{}); err == nil {
		t.Fatal("expected error for cert-less TLS config")
	}
}

func TestListenErrorsOnBadAddr(t *testing.T) {
	p := newPipeline(t, nil, &mockUp{})
	if _, err := ListenUDP("256.256.256.256:53", p); err == nil {
		t.Fatal("expected error for invalid udp addr")
	}
	// Bind a port, then try to bind it again with TCP.
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	if _, err := ListenTCP(occupied.Addr().String(), p); err == nil {
		t.Fatal("expected error for occupied tcp port")
	}
	// Same for UDP.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if _, err := ListenUDP(pc.LocalAddr().String(), p); err == nil {
		t.Fatal("expected error for occupied udp port")
	}
}

func TestDNSHandlerServfailOnNilResponse(t *testing.T) {
	// Handle returns nil for a nil message or one without
	// questions; the handler must turn that into SERVFAIL
	// rather than writing nothing.
	p := newPipeline(t, nil, &mockUp{})
	h := DNSHandler(p, "udp")

	m := new(dns.Msg) // no question -> Handle returns nil
	m.Id = 4242

	rw := &testResponseWriter{msg: make(chan *dns.Msg, 1)}
	h.ServeDNS(rw, m)
	resp := <-rw.msg
	if resp == nil {
		t.Fatal("no message written")
	}
	if resp.Rcode != dns.RcodeServerFailure {
		t.Fatalf("rcode = %d, want SERVFAIL", resp.Rcode)
	}
	if resp.Id != 4242 {
		t.Fatalf("resp.Id = %d, want 4242", resp.Id)
	}
}

// testResponseWriter captures the message passed to WriteMsg.
type testResponseWriter struct {
	msg chan *dns.Msg
	dns.ResponseWriter
}

func (w *testResponseWriter) WriteMsg(m *dns.Msg) error { w.msg <- m; return nil }
func (w *testResponseWriter) LocalAddr() net.Addr       { return dummyAddr{} }
func (w *testResponseWriter) RemoteAddr() net.Addr      { return dummyAddr{} }

type dummyAddr struct{}

func (dummyAddr) Network() string { return "test" }
func (dummyAddr) String() string  { return "test" }

func TestBuildPipelineDefaultsAndCache(t *testing.T) {
	// Built by hand; Load is exercised in the config package.
	cfg := &config.Config{
		Cache:     config.CacheConfig{Enabled: true, Size: 100, MinTTL: 5},
		Upstreams: config.UpstreamsConfig{Default: "udp://127.0.0.1:53"},
	}
	p, err := BuildPipeline(cfg)
	if err != nil {
		t.Fatalf("BuildPipeline: %v", err)
	}
	if p.router == nil {
		t.Fatal("router not built (default routes expected)")
	}
	if p.cache == nil {
		t.Fatal("cache not built although enabled")
	}
	if p.def == nil {
		t.Fatal("default upstream missing")
	}
	if _, ok := p.def.(*upstream.UDPUpstream); !ok {
		t.Fatalf("default upstream type %T, want *upstream.UDPUpstream", p.def)
	}
	// Default routes should route a known pattern to the proxy
	// group; the group is absent here so it falls back to def.
	if _, matched := p.router.Match("app.goo.gl"); !matched {
		t.Fatal("default routes not applied: app.goo.gl did not match")
	}
}

func TestBuildPipelineDisabledCache(t *testing.T) {
	cfg := &config.Config{
		Cache:     config.CacheConfig{Enabled: false},
		Upstreams: config.UpstreamsConfig{Default: "udp://127.0.0.1:53"},
	}
	p, err := BuildPipeline(cfg)
	if err != nil {
		t.Fatalf("BuildPipeline: %v", err)
	}
	if p.cache != nil {
		t.Fatal("cache should be nil when disabled")
	}
	// Serving twice must go upstream both times.
	def := &mockUp{rcode: dns.RcodeSuccess}
	p.def = def
	m := new(dns.Msg)
	m.SetQuestion("nocache.example.", dns.TypeA)
	h := DNSHandler(p, "udp")
	for i := 0; i < 2; i++ {
		rw := &testResponseWriter{msg: make(chan *dns.Msg, 1)}
		h.ServeDNS(rw, m)
		<-rw.msg
	}
	if len(def.recorded()) != 2 {
		t.Fatalf("upstream queries = %d, want 2 (cache disabled)", len(def.recorded()))
	}
	snap := p.Stats().Snapshot()
	if snap.CacheHits != 0 {
		t.Fatalf("cache hits = %d, want 0", snap.CacheHits)
	}
}

func TestBuildPipelineUpstreamGroupsAndRoutes(t *testing.T) {
	cfg := &config.Config{
		Cache: config.CacheConfig{Enabled: true, Size: 10},
		Upstreams: config.UpstreamsConfig{
			Default: "udp://127.0.0.1:53",
			Groups: map[string]string{
				"proxy": "udp://8.8.8.8:53",
				"bad":   "gopher://nope",
			},
		},
		Routes: []config.RouteConfig{{Name: "proxy", Patterns: []string{`^x\.example$`}}},
	}
	if _, err := BuildPipeline(cfg); err == nil {
		t.Fatal("expected error for invalid upstream scheme")
	}

	cfg.Upstreams.Groups = map[string]string{"proxy": "udp://8.8.8.8:53"}
	p, err := BuildPipeline(cfg)
	if err != nil {
		t.Fatalf("BuildPipeline: %v", err)
	}
	if _, ok := p.ups["proxy"]; !ok {
		t.Fatal("proxy group missing")
	}
	if group, matched := p.router.Match("x.example"); !matched || group != "proxy" {
		t.Fatalf("match = %q,%v, want proxy,true", group, matched)
	}
}

func TestBuildPipelineInvalidRoute(t *testing.T) {
	cfg := &config.Config{
		Upstreams: config.UpstreamsConfig{Default: "udp://127.0.0.1:53"},
		Routes:    []config.RouteConfig{{Name: "bad", Patterns: []string{"("}}},
	}
	if _, err := BuildPipeline(cfg); err == nil {
		t.Fatal("expected error for invalid route pattern")
	}
}

func TestBuildPipelineNilConfig(t *testing.T) {
	if _, err := BuildPipeline(nil); err == nil {
		t.Fatal("expected error for nil config")
	}
}

func TestDNSHandlerProtoAttribution(t *testing.T) {
	// DNSHandler threads proto as a per-call parameter; two
	// handlers over the same pipeline must attribute their own
	// protocol without any shared-field mutation (no data race).
	def := &mockUp{rcode: dns.RcodeSuccess}
	p := newPipeline(t, nil, def)

	udpHandler := DNSHandler(p, "udp")
	dotHandler := DNSHandler(p, "dot")

	serve := func(h dns.HandlerFunc, name string) {
		t.Helper()
		m := new(dns.Msg)
		m.SetQuestion(name, dns.TypeA)
		m.Id = 7
		rw := &testResponseWriter{msg: make(chan *dns.Msg, 1)}
		h.ServeDNS(rw, m)
		if resp := <-rw.msg; resp == nil {
			t.Fatalf("%s: no response", name)
		}
	}

	serve(udpHandler, "a.example.")
	serve(dotHandler, "b.example.")
	// Interleave and run some concurrently to shake out races
	// (build with -race to actually detect them). Each query
	// uses a unique name so the cache never serves one (cache
	// hits record proto "cache" by design).
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		n1 := fmt.Sprintf("c%d.example.", i)
		n2 := fmt.Sprintf("d%d.example.", i)
		wg.Add(2)
		go func(n string) { defer wg.Done(); serve(udpHandler, n) }(n1)
		go func(n string) { defer wg.Done(); serve(dotHandler, n) }(n2)
	}
	wg.Wait()

	snap := p.Stats().Snapshot()
	if snap.Total != 42 {
		t.Fatalf("total = %d, want 42", snap.Total)
	}
	var udpCount, dotCount int
	for _, q := range snap.LastQueries {
		switch q.Proto {
		case "udp":
			udpCount++
		case "dot":
			dotCount++
		default:
			t.Fatalf("unexpected proto %q in %+v", q.Proto, q)
		}
	}
	if udpCount == 0 || dotCount == 0 {
		t.Fatalf("udp=%d dot=%d, want both attributed", udpCount, dotCount)
	}
	// The shared field must never have been touched.
	if p.Proto != "" {
		t.Fatalf("Proto = %q, want untouched empty", p.Proto)
	}
}

func TestHandleFallsBackToPipelineProto(t *testing.T) {
	// Handle uses Pipeline.Proto ("udp" default) for attribution.
	def := &mockUp{rcode: dns.RcodeSuccess}
	p := newPipeline(t, nil, def)
	m := new(dns.Msg)
	m.SetQuestion("fallback.example.", dns.TypeA)
	p.Handle(context.Background(), m)
	snap := p.Stats().Snapshot()
	if len(snap.LastQueries) != 1 || snap.LastQueries[0].Proto != "udp" {
		t.Fatalf("proto = %+v, want udp", snap.LastQueries)
	}

	// A pipeline constructed with an explicit Proto gets that
	// label from Handle.
	p2 := NewPipeline(mustRouter(t), nil, nil, def, NewStats())
	p2.Proto = "doh"
	m2 := new(dns.Msg)
	m2.SetQuestion("doh.example.", dns.TypeA)
	p2.Handle(context.Background(), m2)
	snap = p2.Stats().Snapshot()
	if snap.LastQueries[0].Proto != "doh" {
		t.Fatalf("proto = %q, want doh", snap.LastQueries[0].Proto)
	}
}

func mustRouter(t *testing.T) *routing.Router {
	t.Helper()
	r, err := routing.NewRouter("", nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// testTLSConfig builds a self-signed in-memory certificate
// for the DoT listener.
func testTLSConfig(t *testing.T) *tls.Config {
	t.Helper()
	certPEM, keyPEM, err := selfSignedCert("127.0.0.1")
	if err != nil {
		t.Fatalf("self-signed cert: %v", err)
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("key pair: %v", err)
	}
	return &tls.Config{Certificates: []tls.Certificate{cert}}
}

func selfSignedCert(host string) (certPEM, keyPEM []byte, err error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, err
	}
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: host},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           []net.IP{net.ParseIP(host)},
		DNSNames:              []string{host},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		nil
}
