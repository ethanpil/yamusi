package events

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

type delivery struct {
	from  netip.Addr
	event *yxc.Event
}

func TestDelivery(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	l := Listen(ctx, 0, slog.New(slog.DiscardHandler))
	if l.Port() == 0 {
		t.Fatal("no port")
	}
	got, done := make(chan delivery, 10), make(chan struct{})
	go func() {
		defer close(done)
		l.Run(ctx, func(from netip.Addr, event *yxc.Event) { got <- delivery{from, event} })
	}()

	sender, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: l.Port()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sender.Close() }()
	for _, packet := range []string{
		"", "\x00\xff\xfe", "{", "[]", `"text"`, strings.Repeat("[", 60000),
		`{"device_id":"00A0DE0000A6","main":{"volume":42}}`,
		`{"device_id":"00A0DE000602","netusb":{"play_info_updated":true,"play_message":"cut off ` + "\xc3" + `"}}`,
	} {
		if _, err := sender.Write([]byte(packet)); err != nil {
			t.Fatal(err)
		}
	}

	first, second := receive(t, got), receive(t, got)
	if first.from != netip.MustParseAddr("127.0.0.1") || first.event.DeviceID != "00a0de0000a6" ||
		first.event.Main == nil || first.event.Main.Volume == nil || *first.event.Main.Volume != 42 {
		t.Errorf("got %+v", first)
	}
	if second.event.DeviceID != "00a0de000602" || second.event.NetUSB == nil || !second.event.NetUSB.PlayInfoUpdated {
		t.Errorf("got %+v", second)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run didn't end")
	}
	// The port is free again. Another program can take it for a moment, but Run would keep it for good.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if again := Listen(t.Context(), l.Port(), slog.New(slog.DiscardHandler)); again.Port() == l.Port() {
			_ = again.conn.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the port is still in use")
		}
	}
}

func receive(t *testing.T, got <-chan delivery) delivery {
	t.Helper()
	select {
	case d := <-got:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return delivery{}
	}
}

func TestPortInUse(t *testing.T) {
	taken, err := net.ListenUDP("udp4", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	var logs bytes.Buffer
	l := Listen(t.Context(), taken.LocalAddr().(*net.UDPAddr).Port, slog.New(slog.NewTextHandler(&logs, nil)))
	if l.Port() != 0 {
		t.Errorf("got port %d", l.Port())
	}
	if out := logs.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "YAMUSI_EVENT_PORT") {
		t.Errorf("logged %q", out)
	}
	l.Run(t.Context(), nil) // Returns at once.
}

// flakyConn fails, then delivers a packet, and then is closed.
type flakyConn struct{ reads int }

func (c *flakyConn) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	c.reads++
	switch c.reads {
	case 1:
		return 0, netip.AddrPort{}, errors.New("connection reset")
	case 2:
		return copy(b, `{"device_id":"1"}`), netip.MustParseAddrPort("[::ffff:192.0.2.6]:5000"), nil
	default:
		return 0, netip.AddrPort{}, net.ErrClosed
	}
}

func (c *flakyConn) LocalAddr() net.Addr { return &net.UDPAddr{} }
func (c *flakyConn) Close() error        { return nil }

func TestReadingGoesOnAfterAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := &Listener{log: slog.New(slog.DiscardHandler), conn: &flakyConn{}}
		start := time.Now()
		var got []delivery
		l.Run(t.Context(), func(from netip.Addr, event *yxc.Event) { got = append(got, delivery{from, event}) })
		if len(got) != 1 || got[0].from != netip.MustParseAddr("192.0.2.6") {
			t.Errorf("got %+v", got)
		}
		if waited := time.Since(start); waited != retryPause {
			t.Errorf("waited %s after the failure, want %s", waited, retryPause)
		}
	})
}
