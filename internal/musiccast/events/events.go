// Package events receives the changes that receivers announce over UDP.
//
// They only make yamusi react faster. Packets get lost, another program on this computer can take
// over the subscription, and anyone on the network can send false ones. So polling has to be enough,
// and an event is best used as a hint to look at the receiver.
package events

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	// maxPacket is the largest possible UDP packet. Windows fails reads that don't fit.
	maxPacket = 64 << 10
	// retryPause keeps a lasting failure from using a whole processor.
	retryPause = time.Second
)

// Handler gets each event with the address it came from. Recognize the receiver by event.DeviceID,
// if it is set: in a container, all events can seem to come from the same address. Calls come one at
// a time and hold up later events, so it has to return quickly.
type Handler func(from netip.Addr, event *yxc.Event)

// packetConn is the part of net.UDPConn that a Listener needs.
type packetConn interface {
	ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error)
	LocalAddr() net.Addr
	Close() error
}

// Listener receives events from all receivers on one port.
type Listener struct {
	log *slog.Logger
	// conn is nil if the port can't be used.
	conn packetConn
}

// Listen opens the UDP port, or any free one if port is 0. Failing is no reason to stop, so it only
// logs that, and the Listener then receives nothing. Call Run to handle events, which also closes
// the port.
func Listen(ctx context.Context, port int, log *slog.Logger) *Listener {
	conn, err := new(net.ListenConfig).ListenPacket(ctx, "udp4", ":"+strconv.Itoa(port))
	if err != nil {
		log.Warn("can't listen for receiver events, so changes made elsewhere take a few seconds to show. "+
			"Close the program that uses the port, or choose another with YAMUSI_EVENT_PORT",
			"port", port, "error", err)
		return &Listener{log: log}
	}
	return &Listener{log: log, conn: conn.(*net.UDPConn)} // ListenPacket returns nothing else for UDP.
}

// Port returns the port for yxc.WithEventPort. It is 0 if there is none, which that option takes as
// "send no events".
func (l *Listener) Port() int {
	if l.conn == nil {
		return 0
	}
	return l.conn.LocalAddr().(*net.UDPAddr).Port
}

// Run passes events to handle until ctx ends, and then closes the port. It returns at once if there
// is no port.
func (l *Listener) Run(ctx context.Context, handle Handler) {
	if l.conn == nil {
		return
	}
	// Closing wakes up a read that waits.
	stop := context.AfterFunc(ctx, func() { _ = l.conn.Close() })
	defer stop()
	buffer := make([]byte, maxPacket)
	for {
		n, from, err := l.conn.ReadFromUDPAddrPort(buffer)
		if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			// Such as Windows reporting that an earlier packet didn't arrive. The port still works.
			l.log.Debug("reading a receiver event failed", "error", err)
			pause(ctx, retryPause)
			continue
		}
		l.dispatch(from.Addr().Unmap(), buffer[:n], handle)
	}
}

func (l *Listener) dispatch(from netip.Addr, packet []byte, handle Handler) {
	event, err := yxc.ParseEvent(packet)
	if err != nil {
		l.log.Debug("ignored a packet that isn't a receiver event", "from", from, "bytes", len(packet), "error", err)
		return
	}
	handle(from, event)
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
