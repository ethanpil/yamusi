package config

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

// certRetry is how long to wait before files that couldn't be used are read again, even if they
// look unchanged. A file can be read while it is half written, or be replaced within one tick of the
// file system's clock.
const certRetry = 5 * time.Second

// CertReloader serves a certificate from two files and picks up renewed files by itself, so that
// a renewal needs no restart.
type CertReloader struct {
	certFile, keyFile string
	log               *slog.Logger
	now               func() time.Time

	mu    sync.Mutex
	cert  *tls.Certificate
	stamp certStamp
	// retryAt is when to read the files again after a failure. It is zero after a success.
	retryAt time.Time
	// reported holds the problems logged since the files were last fine, because every connection
	// runs into them again.
	reported map[string]bool
}

// certStamp identifies the versions of both files that were last tried.
type certStamp struct {
	certTime, keyTime time.Time
	certSize, keySize int64
}

// NewCertReloader loads the certificate, and fails if it can't be used.
func NewCertReloader(certFile, keyFile string, log *slog.Logger) (*CertReloader, error) {
	r := &CertReloader{
		certFile: certFile, keyFile: keyFile, log: log, now: time.Now, reported: map[string]bool{},
	}
	stamp, err := r.readStamp()
	if err != nil {
		return nil, fmt.Errorf("find the HTTPS certificate: %w", err)
	}
	if err := r.load(); err != nil {
		return nil, err
	}
	r.stamp = stamp
	return r, nil
}

// TLSConfig returns a server configuration that uses the current certificate.
func (r *CertReloader) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: r.GetCertificate}
}

// GetCertificate returns the current certificate, reading the files again if they changed. If the
// new files can't be used, for example because only one of them was replaced so far, the previous
// certificate stays in use.
func (r *CertReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stamp, err := r.readStamp()
	if err != nil {
		// Renewal tools can remove a file for a moment. Looking again next time is enough.
		r.report(err)
		return r.cert, nil
	}
	if stamp == r.stamp {
		if r.retryAt.IsZero() {
			clear(r.reported)
			return r.cert, nil
		}
		if r.now().Before(r.retryAt) {
			return r.cert, nil
		}
	}
	// Remember failed versions too, so that bad files aren't read for every connection.
	r.stamp = stamp
	if err := r.load(); err != nil {
		r.retryAt = r.now().Add(certRetry)
		r.report(err)
		return r.cert, nil
	}
	r.retryAt = time.Time{}
	clear(r.reported)
	r.log.Info("loaded the renewed HTTPS certificate")
	return r.cert, nil
}

// report logs a problem, unless it was logged since the files were last fine.
func (r *CertReloader) report(err error) {
	if problem := err.Error(); !r.reported[problem] {
		r.reported[problem] = true
		r.log.Warn("kept the previous HTTPS certificate", "error", err)
	}
}

func (r *CertReloader) load() error {
	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return fmt.Errorf("load the HTTPS certificate %s with key %s: %w", r.certFile, r.keyFile, err)
	}
	r.cert = &cert
	return nil
}

func (r *CertReloader) readStamp() (certStamp, error) {
	cert, err := os.Stat(r.certFile)
	if err != nil {
		return certStamp{}, err
	}
	key, err := os.Stat(r.keyFile)
	if err != nil {
		return certStamp{}, err
	}
	return certStamp{
		certTime: cert.ModTime(), certSize: cert.Size(),
		keyTime: key.ModTime(), keySize: key.Size(),
	}, nil
}
