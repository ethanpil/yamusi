package config

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

const (
	// ownCertFile holds the certificate that yamusi makes for itself, and its key.
	ownCertFile = "https.pem"
	// ownCertLife is the longest that Apple's systems accept. Nothing happens if it ends while
	// yamusi runs: browsers warn about this certificate anyway.
	ownCertLife  = 825 * 24 * time.Hour
	ownCertRenew = 60 * 24 * time.Hour
)

// OwnCert returns the path of a certificate that yamusi signs itself, in a file that also holds the
// key. It makes one only if there is none that still works, because browsers ask people again
// whether they trust a new one.
func OwnCert(dataDir string, log *slog.Logger) (string, error) {
	path := filepath.Join(dataDir, ownCertFile)
	pair, err := tls.LoadX509KeyPair(path, path)
	if err == nil && time.Until(pair.Leaf.NotAfter) > ownCertRenew {
		return path, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warn("replacing yamusi's own HTTPS certificate, which can't be read", "error", err)
	}
	data, err := newOwnCert(time.Now())
	if err != nil {
		return "", fmt.Errorf("make an HTTPS certificate: %w", err)
	}
	if err := replaceFile(path, data); err != nil {
		return "", fmt.Errorf("save the HTTPS certificate: %w", err)
	}
	log.Info("made an HTTPS certificate. Browsers warn about it once", "file", path)
	return path, nil
}

// newOwnCert returns a new certificate and its key as PEM.
func newOwnCert(now time.Time) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	// Browsers need a name, although it can't cover every address that people use.
	names := []string{"localhost"}
	if host, err := os.Hostname(); err == nil && host != "" && host != "localhost" && validHostName(host) {
		names = append(names, host)
	}
	template := &x509.Certificate{
		// Without a serial number, Go picks a random one. Firefox blocks a repeated one for good.
		Subject:     pkix.Name{CommonName: "yamusi"},
		DNSNames:    names,
		NotBefore:   now.Add(-24 * time.Hour), // For devices whose clock is slow.
		NotAfter:    now.Add(ownCertLife - 24*time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		// It can't sign others, so nobody who trusts it trusts more than this server.
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return append(data, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})...), nil
}

// replaceFile writes a file that only its owner can read, all of it or nothing.
func replaceFile(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	err = errors.Join(err, temp.Close())
	if err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(temp.Name()))
	}
	return nil
}
