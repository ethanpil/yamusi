package main

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/api"
	"github.com/ethanpil/yamusi/internal/config"
)

// TestHTTPSWithoutSettings opens the one address both ways, as a browser does in which somebody
// accepted yamusi's own certificate.
func TestHTTPSWithoutSettings(t *testing.T) {
	cfg := &config.Config{DataDir: filepath.Join(t.TempDir(), "data"), HTTPAddr: "127.0.0.1:0"}
	_, base, stop := runApp(t, cfg)
	defer stop()
	address := base[len("http://"):]

	// A browser opens connections ahead of time. They must not hold up others, or the end.
	silent, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()

	if code, _ := fetch(t, base+api.HealthPath); code != http.StatusOK {
		t.Errorf("HTTP answered %d", code)
	}
	client := &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	defer client.CloseIdleConnections()
	response, err := client.Get("https://" + address + api.HealthPath)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.ProtoMajor != 2 {
		t.Errorf("HTTPS answered %s over %s", response.Status, response.Proto)
	}
}

func TestSharedListener(t *testing.T) {
	plain, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	shared := shareWithTLS(plain, &tls.Config{})
	dial := func() net.Conn {
		t.Helper()
		conn, err := net.Dial("tcp", plain.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	silent, client := dial(), dial()
	if _, err := io.WriteString(client, "GET / HTTP/1.1\r\n"); err != nil {
		t.Fatal(err)
	}
	conn, err := shared.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if line, err := bufio.NewReader(conn).ReadString('\n'); err != nil || line != "GET / HTTP/1.1\r\n" {
		t.Errorf("the server reads %q, %v", line, err)
	}
	// What the server sends from a file takes another way.
	song := bytes.Repeat([]byte("song"), 50_000)
	go func() {
		_, _ = conn.(io.ReaderFrom).ReadFrom(bytes.NewReader(song))
		_ = conn.Close()
	}()
	if got, err := io.ReadAll(client); err != nil || !bytes.Equal(got, song) {
		t.Errorf("the client got %d bytes, %v", len(got), err)
	}

	if err := shared.Close(); err != nil {
		t.Error(err)
	}
	if _, err := shared.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("after the end, Accept returns %v", err)
	}
	if err := silent.SetReadDeadline(time.Now().Add(firstByteTimeout / 2)); err != nil {
		t.Fatal(err)
	}
	if _, err := silent.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a silent connection stays open after the end: %v", err)
	}
	_ = shared.Close() // A second time does no harm.
}
