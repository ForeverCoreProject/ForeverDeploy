package certs

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func readCerts(t *testing.T, path string) []*x509.Certificate {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []*x509.Certificate
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return out
		}
		c, err := x509.ParseCertificate(b.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
}

func TestMakeWritesAChainTheClientAccepts(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	res, err := Make(dir, ServerDays, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.NewCA || !res.NewServer {
		t.Fatalf("first run: %+v, want a new CA and server certificate", res)
	}
	chain := readCerts(t, filepath.Join(dir, CertFile))
	if len(chain) != 2 {
		t.Fatalf("forever.cert.pem holds %d certificates, want the server's and the CA's", len(chain))
	}
	ca := readCerts(t, filepath.Join(dir, CACertFile))[0]
	if !ca.IsCA || !ca.PermittedDNSDomainsCritical || len(ca.PermittedDNSDomains) != 1 ||
		ca.PermittedDNSDomains[0] != Domain {
		t.Fatalf("CA is not restricted to %s: %+v", Domain, ca.PermittedDNSDomains)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	if _, err := chain[0].Verify(x509.VerifyOptions{DNSName: Host, Roots: pool, CurrentTime: now}); err != nil {
		t.Fatalf("server certificate does not verify for %s: %v", Host, err)
	}
	if days := chain[0].NotAfter.Sub(chain[0].NotBefore).Hours() / 24; days > MaxServerDays {
		t.Fatalf("server certificate lasts %.0f days, Apple refuses more than %d", days, MaxServerDays)
	}
	for _, f := range []string{KeyFile, CAKeyFile} {
		st, err := os.Stat(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v, want 0600", f, st.Mode().Perm())
		}
	}
}

func TestMakeKeepsTheCAAndAGoodServerCertificate(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if _, err := Make(dir, ServerDays, false, now); err != nil {
		t.Fatal(err)
	}
	ca1, _ := os.ReadFile(filepath.Join(dir, CACertFile))
	cert1, _ := os.ReadFile(filepath.Join(dir, CertFile))

	res, err := Make(dir, ServerDays, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.NewCA || res.NewServer {
		t.Fatalf("second run replaced something: %+v", res)
	}
	if cert2, _ := os.ReadFile(filepath.Join(dir, CertFile)); string(cert2) != string(cert1) {
		t.Fatal("a good server certificate was replaced")
	}

	// renewing, or one ending within 30 days, makes a new server certificate under the same CA
	for name, run := range map[string]func() (Result, error){
		"renew":    func() (Result, error) { return Make(dir, ServerDays, true, now) },
		"expiring": func() (Result, error) { return Make(dir, ServerDays, false, now.AddDate(0, 0, ServerDays-10)) },
	} {
		res, err := run()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.NewCA || !res.NewServer {
			t.Fatalf("%s: %+v, want a new server certificate only", name, res)
		}
		if ca2, _ := os.ReadFile(filepath.Join(dir, CACertFile)); string(ca2) != string(ca1) {
			t.Fatalf("%s: the CA changed, which breaks every launcher built with it", name)
		}
	}
}

func TestMakeRefusesHalfACA(t *testing.T) {
	dir := t.TempDir()
	if _, err := Make(dir, ServerDays, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, CAKeyFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := Make(dir, ServerDays, true, time.Now()); err == nil {
		t.Fatal("a CA certificate without its key made a new CA instead of stopping")
	}
}

func TestMakeRefusesALifetimeAppleRejects(t *testing.T) {
	if _, err := Make(t.TempDir(), MaxServerDays+1, false, time.Now()); err == nil {
		t.Fatalf("%d days accepted", MaxServerDays+1)
	}
}
