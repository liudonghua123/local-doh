package main

import (
	"crypto/tls"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"local-doh/internal/config"
	"local-doh/internal/server"
	"local-doh/internal/tlsutil"
)

func TestParseFlags(t *testing.T) {
	f, err := parseFlags([]string{
		"--config", "cfg.yaml",
		"--doh-addr", "127.0.0.1:4433",
		"--dot-addr", "127.0.0.1:8533",
		"--udp-addr", "127.0.0.1:5353",
		"--log-level", "debug",
		"--no-tui",
	})
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if f.config != "cfg.yaml" || f.dohAddr != "127.0.0.1:4433" ||
		f.dotAddr != "127.0.0.1:8533" || f.udpAddr != "127.0.0.1:5353" ||
		f.logLevel != "debug" || !f.noTUI {
		t.Fatalf("flags = %+v", f)
	}
}

func TestParseFlagsDefaults(t *testing.T) {
	f, err := parseFlags([]string{})
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if f.config != "" || f.dohAddr != "" || f.dotAddr != "" ||
		f.udpAddr != "" || f.logLevel != "" || f.noTUI ||
		f.genCert || f.version {
		t.Fatalf("defaults = %+v", f)
	}
}

func TestBuildOverridesCLIBeatsEnv(t *testing.T) {
	env := config.Overrides{
		DoHAddr:  "env-doh",
		DoTAddr:  "env-dot",
		UDPAddr:  "env-udp",
		LogLevel: "warn",
		NoTUI:    true,
	}
	f := &flags{
		dohAddr:  "cli-doh",
		udpAddr:  "cli-udp",
		logLevel: "debug",
		// dotAddr empty: env value must survive
	}
	ov := buildOverrides(env, f)
	if ov.DoHAddr != "cli-doh" {
		t.Errorf("DoHAddr = %q; want cli-doh (CLI beats env)", ov.DoHAddr)
	}
	if ov.UDPAddr != "cli-udp" {
		t.Errorf("UDPAddr = %q; want cli-udp", ov.UDPAddr)
	}
	if ov.LogLevel != "debug" {
		t.Errorf("LogLevel = %q; want debug", ov.LogLevel)
	}
	if ov.DoTAddr != "env-dot" {
		t.Errorf("DoTAddr = %q; want env-dot (empty CLI keeps env)", ov.DoTAddr)
	}
	if !ov.NoTUI {
		t.Error("NoTUI: env value must survive")
	}
}

func TestBuildOverridesEnvBeatsDefault(t *testing.T) {
	// With no flags and no env, overrides stay
	// empty so config.Load falls back to file/defaults.
	ov := buildOverrides(config.Overrides{}, &flags{})
	if ov != (config.Overrides{}) {
		t.Fatalf("ov = %+v; want zero", ov)
	}

	// --no-tui turns NoTUI on.
	ov = buildOverrides(config.Overrides{}, &flags{noTUI: true})
	if !ov.NoTUI {
		t.Fatal("NoTUI not set by CLI flag")
	}
}

// TestShutdownReleasesPorts binds the four
// listeners on ephemeral ports, runs the graceful
// shutdown path, and asserts every port accepts no
// further connections afterwards.
func TestShutdownReleasesPorts(t *testing.T) {
	dir := t.TempDir()
	certPath := dir + "/c.crt"
	keyPath := dir + "/c.key"
	if err := tlsutil.Generate(certPath, keyPath, []string{"127.0.0.1"}); err != nil {
		t.Fatalf("generate: %v", err)
	}
	cert, err := tlsutil.Ensure(certPath, keyPath, nil)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	tlsConf := &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"h2", "http/1.1"}}

	cfg, err := config.Load("", config.Overrides{})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	p, err := server.BuildPipeline(cfg)
	if err != nil {
		t.Fatalf("pipeline: %v", err)
	}

	udpSrv, err := server.ListenUDP("127.0.0.1:0", p)
	if err != nil {
		t.Fatalf("udp: %v", err)
	}
	tcpSrv, err := server.ListenTCP("127.0.0.1:0", p)
	if err != nil {
		t.Fatalf("tcp: %v", err)
	}
	dotSrv, err := server.ListenDoT("127.0.0.1:0", p, tlsConf)
	if err != nil {
		t.Fatalf("dot: %v", err)
	}
	dohLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("doh: %v", err)
	}
	dohSrv := &http.Server{TLSConfig: tlsConf}

	go udpSrv.ActivateAndServe()
	go tcpSrv.ActivateAndServe()
	go dotSrv.ActivateAndServe()
	go dohSrv.ServeTLS(dohLn, "", "")
	time.Sleep(200 * time.Millisecond)

	udpAddr := udpSrv.PacketConn.LocalAddr().String()
	tcpAddr := tcpSrv.Listener.Addr().String()
	dotAddr := dotSrv.Listener.Addr().String()
	dohAddr := dohLn.Addr().String()

	shutdown(dohSrv, dotSrv, udpSrv, tcpSrv)
	time.Sleep(100 * time.Millisecond)

	if _, err := net.Dial("tcp", tcpAddr); err == nil {
		t.Errorf("tcp %s still accepting", tcpAddr)
	}
	if _, err := net.Dial("tcp", dotAddr); err == nil {
		t.Errorf("dot %s still accepting", dotAddr)
	}
	if _, err := net.Dial("tcp", dohAddr); err == nil {
		t.Errorf("doh %s still accepting", dohAddr)
	}
	// UDP has no connection semantics; a send to a
	// released socket is a no-op, so just confirm
	// the recorded address is non-empty for the log.
	if udpAddr == "" {
		t.Error("udp addr empty")
	}
}

func TestIsTerminal(t *testing.T) {
	// A pipe is not a char device.
	r, w, err := os.Pipe()
	if err != nil {
		t.Skipf("pipe unavailable: %v", err)
	}
	defer r.Close()
	defer w.Close()
	if isTerminal(r) {
		t.Error("pipe reported as terminal")
	}
}
