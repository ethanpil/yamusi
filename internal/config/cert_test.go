package config

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newPair returns a self-signed certificate and its key as PEM.
func newPair(t *testing.T, serial int64) (cert, key []byte) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
}

// write replaces a file and gives it a distinct modification time.
func write(t *testing.T, path string, data []byte, at time.Time) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// servedSerial makes a real handshake and returns the serial number of the certificate.
func servedSerial(t *testing.T, cfg *tls.Config) int64 {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	server := tls.Server(a, cfg)
	go func() { _ = server.Handshake() }() // The client side reports failures.
	client := tls.Client(b, &tls.Config{InsecureSkipVerify: true})
	if err := client.Handshake(); err != nil {
		t.Fatal(err)
	}
	return client.ConnectionState().PeerCertificates[0].SerialNumber.Int64()
}

func TestCertReloader(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	start := time.Now().Add(-time.Hour)
	cert1, key1 := newPair(t, 1)
	write(t, certFile, cert1, start)
	write(t, keyFile, key1, start)

	var logs bytes.Buffer
	r, err := NewCertReloader(certFile, keyFile, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	cfg := r.TLSConfig()
	expect := func(when string, want int64) {
		t.Helper()
		if got := servedSerial(t, cfg); got != want {
			t.Errorf("%s: served certificate %d, want %d", when, got, want)
		}
	}
	expect("at start", 1)

	cert2, key2 := newPair(t, 2)
	write(t, certFile, cert2, start.Add(time.Minute))
	expect("with only the certificate replaced", 1)
	expect("again", 1)
	if n := strings.Count(logs.String(), "kept the previous"); n != 1 {
		t.Errorf("a bad pair must be reported once, got %d", n)
	}
	write(t, keyFile, key2, start.Add(time.Minute))
	expect("after the renewal", 2)

	if err := os.Remove(certFile); err != nil {
		t.Fatal(err)
	}
	expect("with a missing file", 2)
}

func TestCertReloaderRetriesFilesThatLookUnchanged(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	start := time.Now().Add(-time.Hour)
	cert1, key1 := newPair(t, 1)
	write(t, certFile, cert1, start)
	write(t, keyFile, key1, start)
	var logs bytes.Buffer
	r, err := NewCertReloader(certFile, keyFile, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	now := start
	r.now = func() time.Time { return now }
	cfg := r.TLSConfig()
	expect := func(when string, serial int64, problems int) {
		t.Helper()
		if got := servedSerial(t, cfg); got != serial {
			t.Errorf("%s: served certificate %d, want %d", when, got, serial)
		}
		if got := strings.Count(logs.String(), "kept the previous"); got != problems {
			t.Errorf("%s: %d problems logged, want %d", when, got, problems)
		}
	}

	// The key is caught half written: right size and time, wrong contents.
	cert2, key2 := newPair(t, 2)
	later := start.Add(time.Minute)
	write(t, certFile, cert2, later)
	write(t, keyFile, bytes.Repeat([]byte("x"), len(key2)), later)
	expect("half written", 1, 1)
	now = now.Add(certRetry)
	expect("still half written", 1, 1)
	write(t, keyFile, key2, later)
	expect("before the retry", 1, 1)
	now = now.Add(certRetry)
	expect("after the retry", 2, 1)

	// Other problems are logged once each, and again if they come back after a good spell.
	remove := func() {
		t.Helper()
		if err := os.Remove(keyFile); err != nil {
			t.Fatal(err)
		}
	}
	remove()
	expect("missing", 2, 2)
	expect("still missing", 2, 2)
	write(t, keyFile, key2, later)
	expect("back", 2, 2)
	remove()
	expect("missing again", 2, 3)
}

func TestCertReloaderRefusesBadFilesAtStart(t *testing.T) {
	dir := t.TempDir()
	cert, _ := newPair(t, 1)
	_, otherKey := newPair(t, 2)
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if _, err := NewCertReloader(certFile, keyFile, slog.Default()); err == nil {
		t.Error("missing files must fail")
	}
	write(t, certFile, cert, time.Now())
	write(t, keyFile, otherKey, time.Now())
	if _, err := NewCertReloader(certFile, keyFile, slog.Default()); err == nil {
		t.Error("a key for another certificate must fail")
	}
}
