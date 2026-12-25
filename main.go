// Command local-doh is a local DNS server exposing
// DoH (RFC 8484 + Google JSON), DoT and plain
// UDP/TCP listeners on top of a routing table with
// per-domain upstream groups and a TTL cache.
package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/miekg/dns"
	"github.com/spf13/pflag"

	"local-doh/internal/config"
	"local-doh/internal/server"
	"local-doh/internal/tlsutil"
	"local-doh/internal/ui"
	"local-doh/internal/version"
)

// shutdownTimeout bounds the graceful shutdown of all
// listeners.
const shutdownTimeout = 3 * time.Second

// subscribeInterval is how often the colored-log mode
// drains new query entries from Stats.
const subscribeInterval = 500 * time.Millisecond

// flags holds the parsed CLI flags.
type flags struct {
	config   string
	dohAddr  string
	dotAddr  string
	udpAddr  string
	logLevel string
	noTUI    bool
	genCert  bool
	version  bool
}

// parseFlags parses args into a flags struct.
func parseFlags(args []string) (*flags, error) {
	fs := pflag.NewFlagSet("local-doh", pflag.ContinueOnError)
	f := &flags{}
	fs.StringVar(&f.config, "config", "", "path to YAML config")
	fs.StringVar(&f.dohAddr, "doh-addr", "", "DoH listen address (overrides config)")
	fs.StringVar(&f.dotAddr, "dot-addr", "", "DoT listen address (overrides config)")
	fs.StringVar(&f.udpAddr, "udp-addr", "", "UDP/TCP listen address (overrides config)")
	fs.StringVar(&f.logLevel, "log-level", "", "log level: debug|info|warn|error")
	fs.BoolVar(&f.noTUI, "no-tui", false, "disable TUI, use colored logs")
	fs.BoolVar(&f.genCert, "gen-cert", false, "generate self-signed cert and exit")
	fs.BoolVar(&f.version, "version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	return f, nil
}

// buildOverrides merges the environment layer with the
// CLI layer. Priority: CLI > env. Starting from
// FromEnv() and overwriting only non-empty flags gives
// exactly that. --no-tui is sticky: once set by env or
// CLI it cannot be unset.
func buildOverrides(env config.Overrides, f *flags) config.Overrides {
	ov := env
	if f.dohAddr != "" {
		ov.DoHAddr = f.dohAddr
	}
	if f.dotAddr != "" {
		ov.DoTAddr = f.dotAddr
	}
	if f.udpAddr != "" {
		ov.UDPAddr = f.udpAddr
	}
	if f.logLevel != "" {
		ov.LogLevel = f.logLevel
	}
	if f.noTUI {
		ov.NoTUI = true
	}
	return ov
}

// isTerminal reports whether f refers to a terminal.
// On Windows os.Stat's ModeCharDevice is a coarse but
// adequate proxy: console handles report it, pipes and
// redirected files do not.
func isTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// fatalf prints an error and exits non-zero.
func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

// fileExists reports whether path exists.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func main() {
	f, err := parseFlags(os.Args[1:])
	if err != nil {
		fatalf("flags: %v", err)
	}

	if f.version {
		fmt.Println("local-doh", version.Version)
		return
	}

	ov := buildOverrides(config.FromEnv(), f)
	cfg, err := config.Load(f.config, ov)
	if err != nil {
		fatalf("config: %v", err)
	}
	for _, w := range cfg.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	// --udp-addr is documented as the UDP/TCP
	// listen address; config.Load only maps it to
	// Listen.UDP, so mirror it to Listen.TCP here.
	// (The config layer has no TCP override field.)
	if f.udpAddr != "" {
		cfg.Listen.TCP = f.udpAddr
	}

	if f.genCert {
		// Idempotent: existing cert+key are left
		// untouched, matching tlsutil.Ensure.
		if fileExists(cfg.TLS.Cert) && fileExists(cfg.TLS.Key) {
			fmt.Println("already exists:", cfg.TLS.Cert, cfg.TLS.Key)
			return
		}
		if err := tlsutil.Generate(cfg.TLS.Cert, cfg.TLS.Key, cfg.TLS.Hosts); err != nil {
			fatalf("gen-cert: %v", err)
		}
		fmt.Println("generated:", cfg.TLS.Cert, cfg.TLS.Key)
		return
	}

	run(cfg)
}

// run assembles the pipeline, binds all four listeners,
// serves until SIGINT/SIGTERM and shuts down gracefully.
func run(cfg *config.Config) {
	cert, err := tlsutil.Ensure(cfg.TLS.Cert, cfg.TLS.Key, cfg.TLS.Hosts)
	if err != nil {
		fatalf("tls: %v", err)
	}

	pipeline, err := server.BuildPipeline(cfg)
	if err != nil {
		fatalf("pipeline: %v", err)
	}

	// Bind all four listeners up front so bind errors
	// surface before the banner prints.
	udpSrv, err := server.ListenUDP(cfg.Listen.UDP, pipeline)
	if err != nil {
		fatalf("udp: %v", err)
	}
	tcpSrv, err := server.ListenTCP(cfg.Listen.TCP, pipeline)
	if err != nil {
		fatalf("tcp: %v", err)
	}

	tlsConf := &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h2", "http/1.1"},
	}
	dotSrv, err := server.ListenDoT(cfg.Listen.DoT, pipeline, tlsConf)
	if err != nil {
		fatalf("dot: %v", err)
	}

	dohLn, err := net.Listen("tcp", cfg.Listen.DoH)
	if err != nil {
		fatalf("doh: %v", err)
	}
	dohSrv := &http.Server{
		Handler:   server.DohHandler(pipeline),
		TLSConfig: tlsConf,
	}

	serveErr := make(chan error, 4)
	go func() { serveErr <- udpSrv.ActivateAndServe() }()
	go func() { serveErr <- tcpSrv.ActivateAndServe() }()
	go func() { serveErr <- dotSrv.ActivateAndServe() }()
	go func() { serveErr <- dohSrv.ServeTLS(dohLn, "", "") }()

	fmt.Printf("local-doh %s | doh %s | dot %s | udp %s | tcp %s\n",
		version.Version, cfg.Listen.DoH, cfg.Listen.DoT, cfg.Listen.UDP, cfg.Listen.TCP)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)

	// TUI mode blocks until the user quits; log mode
	// returns on signal. After either, shut down.
	if !cfg.NoTUI && (isTerminal(os.Stdout) || isTerminal(os.Stderr)) {
		_ = ui.RunTUI(ui.Options{
			GetStats:   func() server.StatsSnapshot { return pipeline.Stats().Snapshot() },
			ResetStats: pipeline.Stats().Reset,
			Version:    version.Version,
			Listeners: []ui.Listener{
				{Proto: "doh", Addr: cfg.Listen.DoH},
				{Proto: "dot", Addr: cfg.Listen.DoT},
				{Proto: "udp", Addr: cfg.Listen.UDP},
				{Proto: "tcp", Addr: cfg.Listen.TCP},
			},
		})
	} else {
		sub := pipeline.Stats().Subscribe(subscribeInterval)
	loop:
		for {
			select {
			case e := <-sub:
				fmt.Println(ui.LogLine(e))
			case <-sig:
				break loop
			}
		}
	}

	shutdown(dohSrv, dotSrv, udpSrv, tcpSrv)
}

// shutdown gracefully stops all four listeners within
// shutdownTimeout.
func shutdown(dohSrv *http.Server, dotSrv, udpSrv, tcpSrv *dns.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	_ = dohSrv.Shutdown(ctx)
	_ = dotSrv.ShutdownContext(ctx)
	_ = udpSrv.ShutdownContext(ctx)
	_ = tcpSrv.ShutdownContext(ctx)
}
