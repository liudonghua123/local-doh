package tlsutil

import (
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestGenerateAndReuse(t *testing.T) {
	dir := t.TempDir()
	c, k := filepath.Join(dir, "c.crt"), filepath.Join(dir, "c.key")
	hosts := []string{"dev.localhost", "localhost", "127.0.0.1"}
	if err := Generate(c, k, hosts); err != nil {
		t.Fatal(err)
	}
	cert1, err := tls.LoadX509KeyPair(c, k)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(cert1.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}

	// ECDSA P-256 key.
	if pub, ok := leaf.PublicKey.(*ecdsa.PublicKey); !ok {
		t.Fatalf("public key type %T, want *ecdsa.PublicKey", leaf.PublicKey)
	} else if pub.Curve.Params().Name != "P-256" {
		t.Fatalf("curve = %s, want P-256", pub.Curve.Params().Name)
	}

	// Long-lived: NotBefore back-dated, NotAfter ~825 days.
	if leaf.NotBefore.After(time.Now()) {
		t.Fatalf("NotBefore %v not back-dated", leaf.NotBefore)
	}
	if !leaf.NotAfter.After(time.Now().Add(800 * 24 * time.Hour)) {
		t.Fatalf("cert too short-lived: %v", leaf.NotAfter)
	}

	// SANs: DNS names and IPs mapped into one set.
	found := map[string]bool{}
	for _, h := range leaf.DNSNames {
		found[h] = true
	}
	for _, ip := range leaf.IPAddresses {
		found[ip.String()] = true
	}
	for _, want := range hosts {
		if !found[want] {
			t.Errorf("SAN missing %q (have %v)", want, found)
		}
	}

	// CA material.
	if !leaf.IsCA {
		t.Error("IsCA = false, want true")
	}
	if !leaf.BasicConstraintsValid {
		t.Error("BasicConstraintsValid = false")
	}
	if leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 ||
		leaf.KeyUsage&x509.KeyUsageCertSign == 0 {
		t.Errorf("KeyUsage = %d, want DigitalSignature|CertSign", leaf.KeyUsage)
	}
	var serverAuth bool
	for _, eku := range leaf.ExtKeyUsage {
		if eku == x509.ExtKeyUsageServerAuth {
			serverAuth = true
		}
	}
	if !serverAuth {
		t.Error("ExtKeyUsage missing ServerAuth")
	}

	// Key file written with 0600. Windows does not
	// store Unix permission bits (Stat reports 0666
	// regardless), so only check on Unix.
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(k)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("key mode = %o, want 600", perm)
		}
	}

	// Ensure loads the existing pair.
	if _, err := Ensure(c, k, hosts); err != nil {
		t.Fatal(err)
	}
	// Ensure must not regenerate existing files.
	b1, err := os.ReadFile(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(c, k, hosts); err != nil {
		t.Fatal(err)
	}
	b2, err := os.ReadFile(c)
	if err != nil {
		t.Fatal(err)
	}
	if string(b1) != string(b2) {
		t.Fatal("Ensure must not regenerate existing cert")
	}
}

func TestEnsureGeneratesWhenMissing(t *testing.T) {
	dir := t.TempDir()
	c, k := filepath.Join(dir, "c.crt"), filepath.Join(dir, "c.key")
	cert, err := Ensure(c, k, []string{"only.localhost"})
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != "only.localhost" {
		t.Fatalf("DNSNames = %v, want [only.localhost]", leaf.DNSNames)
	}
	if _, err := os.Stat(c); err != nil {
		t.Fatalf("cert not written: %v", err)
	}
	if _, err := os.Stat(k); err != nil {
		t.Fatalf("key not written: %v", err)
	}
}
