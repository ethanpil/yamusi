package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/api"
	"github.com/ethanpil/yamusi/internal/config"
)

// runCommand runs yamusi with the given variables and returns its exit code and output.
func runCommand(ctx context.Context, vars map[string]string, args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(ctx, env{strings.NewReader(""), &out, &errOut, func(name string) (string, bool) {
		value, ok := vars[name]
		return value, ok
	}}, args)
	return code, out.String(), errOut.String()
}

func TestCommandLine(t *testing.T) {
	tests := []struct {
		name string
		args []string
		code int
		// want is part of the output, on either stream.
		want string
	}{
		{"help", []string{"help"}, exitOK, "healthcheck"},
		{"help flag", []string{"--help"}, exitOK, "Commands:"},
		{"serve help", []string{"serve", "-h"}, exitOK, "YAMUSI_DATA_DIR"},
		{"version", []string{"version"}, exitOK, "yamusi dev"},
		{"version with arguments", []string{"version", "x"}, exitUsage, "no arguments"},
		{"unknown command", []string{"dance"}, exitUsage, `unknown command "dance"`},
		{"unknown flag without a command", []string{"--dance"}, exitUsage, "dance"},
		{"leftover argument", []string{"serve", "now"}, exitUsage, `"now"`},
		{"simulate help", []string{"simulate", "-h"}, exitOK, "refuse-pause"},
		{"simulate too slowly", []string{"simulate", "--speed", "0"}, exitUsage, "--speed"},
		{"simulate at a bad address", []string{"simulate", "--addr", "here"}, exitUsage, "--addr"},
		{"check help", []string{"check", "-h"}, exitOK, "event-port"},
		{"check too loudly", []string{"check", "--volume", "100"}, exitUsage, "--volume"},
		{"check with a bad port", []string{"check", "--event-port", "70000"}, exitUsage, "--event-port"},
		{"check with a leftover argument", []string{"check", "192.0.2.1"}, exitUsage, "--host"},
		{"check an unknown type of file", []string{"check", "--listen", "127.0.0.1:0", "--file", "song.ogg"}, exitFailed, "Use FLAC"},
		{"bad configuration", []string{"--http-addr", "nonsense"}, exitUsage, "--http-addr"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			code, stdout, stderr := runCommand(t.Context(), nil, test.args...)
			if code != test.code || !strings.Contains(stdout+stderr, test.want) {
				t.Errorf("code %d, want %d with %q; output:\n%s%s", code, test.code, test.want, stdout, stderr)
			}
		})
	}
	if _, stdout, _ := runCommand(t.Context(), nil, "help"); strings.Contains(stdout, "openapi") {
		t.Error("the help lists a hidden command")
	}
}

func TestOpenAPIDocumentIsUpToDate(t *testing.T) {
	saved, err := os.ReadFile(filepath.Join("..", "..", "api", "openapi.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, current, _ := runCommand(t.Context(), nil, "openapi")
	if current != string(saved) {
		t.Error(`api/openapi.json is out of date: run "make openapi"`)
	}
}

func TestLocalAddress(t *testing.T) {
	for in, want := range map[string]string{
		":8480":           "127.0.0.1:8480",
		"0.0.0.0:80":      "127.0.0.1:80",
		"[::]:80":         "[::1]:80",
		"192.0.2.10:8480": "192.0.2.10:8480",
		"music.local:80":  "music.local:80",
	} {
		if got, err := localAddress(in); err != nil || got != want {
			t.Errorf("localAddress(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestHealthcheck(t *testing.T) {
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/health" {
			t.Errorf("asked %s", r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	vars := map[string]string{"YAMUSI_HTTP_ADDR": server.Listener.Addr().String()}
	if code, _, stderr := runCommand(t.Context(), vars, "healthcheck"); code != exitOK {
		t.Errorf("a healthy server gave code %d: %s", code, stderr)
	}
	status = http.StatusServiceUnavailable
	if code, _, _ := runCommand(t.Context(), vars, "healthcheck"); code != exitFailed {
		t.Errorf("an unhealthy server gave code %d", code)
	}
	server.Close()
	if code, _, _ := runCommand(t.Context(), vars, "healthcheck"); code != exitFailed {
		t.Errorf("a missing server gave code %d", code)
	}
}

// writeCert creates a certificate for this machine and returns a pool that trusts it.
func writeCert(t *testing.T, certFile, keyFile string) *x509.CertPool {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "yamusi test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	for name, data := range map[string][]byte{certFile: certPEM, keyFile: keyPEM} {
		if err := os.WriteFile(name, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certPEM)
	return pool
}

// TestServerLifecycle runs the real server on HTTP and HTTPS and stops it while a client follows
// live updates, which must not hold up the shutdown.
func TestServerLifecycle(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		DataDir: filepath.Join(dir, "data"), HTTPAddr: "127.0.0.1:0", HTTPSAddr: "127.0.0.1:0",
		TLSCert: filepath.Join(dir, "cert.pem"), TLSKey: filepath.Join(dir, "key.pem"),
	}
	pool := writeCert(t, cfg.TLSCert, cfg.TLSKey)
	log := slog.New(slog.DiscardHandler)
	a, err := newApp(t.Context(), cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	listeners, err := listen(cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	stopped := make(chan error, 1)
	go func() { stopped <- runServer(ctx, a, listeners, log) }()

	client := &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{RootCAs: pool},
	}}
	defer client.CloseIdleConnections()
	get := func(url string) *http.Response {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s answered %s", url, response.Status)
		}
		return response
	}

	secure := get("https://" + listeners[1].Addr().String() + api.HealthPath)
	defer secure.Body.Close()
	if secure.ProtoMajor != 2 {
		t.Errorf("HTTPS uses %s, want HTTP/2", secure.Proto)
	}
	events := get("http://" + listeners[0].Addr().String() + "/api/v1/events")
	defer events.Body.Close()
	first := make([]byte, len("event: state"))
	if _, err := io.ReadFull(events.Body, first); err != nil || string(first) != "event: state" {
		t.Fatalf("live updates begin with %q, %v", first, err)
	}

	start := time.Now()
	stop()
	select {
	case err := <-stopped:
		if err != nil {
			t.Errorf("the server stopped with %v", err)
		}
	case <-time.After(shutdownTimeout + 5*time.Second):
		t.Fatal("the server didn't stop")
	}
	if took := time.Since(start); took >= shutdownTimeout {
		t.Errorf("stopping took %s: an open stream held it up", took)
	}
	if err := a.close(); err != nil {
		t.Error(err)
	}
}

func TestServeReportsABusyPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	code, _, stderr := runCommand(t.Context(), map[string]string{
		"YAMUSI_HTTP_ADDR": busy.Addr().String(), "YAMUSI_DATA_DIR": t.TempDir(),
	})
	if code != exitFailed || !strings.Contains(stderr, "open the HTTP address") {
		t.Errorf("code %d, output:\n%s", code, stderr)
	}
}
