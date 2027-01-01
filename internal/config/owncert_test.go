package config

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOwnCert(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	read := func(when string) []byte {
		t.Helper()
		path, err := OwnCert(dir, log)
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	first := read("at first")
	pair, err := tls.X509KeyPair(first, first)
	if err != nil {
		t.Fatal(err)
	}
	cert := pair.Leaf
	// Browsers let nobody continue if one of these is wrong.
	if cert.IsCA || cert.NotAfter.Sub(cert.NotBefore) > 825*24*time.Hour || cert.SerialNumber.BitLen() < 32 {
		t.Errorf("bad certificate: CA %v, from %s to %s, serial number %s",
			cert.IsCA, cert.NotBefore, cert.NotAfter, cert.SerialNumber)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, DNSName: "localhost"}); err != nil {
		t.Errorf("a browser that trusts it: %v", err)
	}
	if !bytes.Equal(read("after a restart"), first) {
		t.Error("a restart must keep the certificate, or browsers ask again")
	}

	old, err := newOwnCert(time.Now().Add(-ownCertLife + ownCertRenew - time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"old": old, "damaged": first[:len(first)/2], "empty": nil} {
		if err := os.WriteFile(filepath.Join(dir, ownCertFile), content, 0o600); err != nil {
			t.Fatal(err)
		}
		renewed := read(name)
		if bytes.Equal(renewed, content) || bytes.Equal(renewed, first) {
			t.Errorf("%s: the certificate wasn't replaced", name)
		}
		if block, _ := pem.Decode(renewed); block == nil {
			t.Errorf("%s: the new file is no certificate", name)
		}
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Errorf("%d files are left, %v", len(files), err)
	}
}

func TestOwnCertReportsADirectoryThatIsMissing(t *testing.T) {
	if _, err := OwnCert(filepath.Join(t.TempDir(), "missing"), slog.New(slog.DiscardHandler)); err == nil {
		t.Error("no error")
	}
}
