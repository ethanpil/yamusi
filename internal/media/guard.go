package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// ErrStationAddress means that a station has an address that yamusi doesn't connect to.
var ErrStationAddress = errors.New("the station's address isn't allowed")

const (
	dialTimeout = 10 * time.Second
	// silenceTimeout ends a connection that sends nothing. Stations send all the time.
	silenceTimeout = 15 * time.Second
	maxHeaderSize  = 256 << 10
)

// blocked holds networks that no station is in, beyond those that netip knows by name.
var blocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),          // This host.
	netip.MustParsePrefix("240.0.0.0/4"),        // Reserved, and broadcast.
	netip.MustParsePrefix("100.100.100.200/32"), // Cloud metadata at Alibaba.
	netip.MustParsePrefix("fd00:ec2::254/128"),  // Cloud metadata at Amazon.
}

// embedding holds the IPv6 networks that carry an IPv4 address, and where in it.
var embedding = []struct {
	network netip.Prefix
	at      int
}{
	{netip.MustParsePrefix("64:ff9b::/96"), 12}, // NAT64.
	{netip.MustParsePrefix("2002::/16"), 2},     // 6to4.
}

// allowedAddress decides which addresses stations may have. People type in stations, playlists come
// from anywhere, and both can redirect, so yamusi could be made to ask for things that only this
// machine can reach. It therefore never connects to itself (services that trust local
// connections) or to link-local addresses (the metadata of cloud machines, with passwords).
//
// Private addresses are allowed for stations that people enter: an Icecast server at home is a normal
// thing to listen to, and everyone who can add a station is in that network already. Strangers may not
// lead there: see trail.
func allowedAddress(addr netip.Addr, allowLoopback bool) bool {
	addr = effective(addr)
	if addr.IsLoopback() {
		return allowLoopback
	}
	for _, network := range blocked {
		if network.Contains(addr) {
			return false
		}
	}
	return addr.IsGlobalUnicast() // Not unspecified, link-local, or multicast.
}

// effective returns the address that packets end up at, without what IPv6 wraps around it.
func effective(addr netip.Addr) netip.Addr {
	addr = addr.Unmap().WithZone("")
	for _, e := range embedding {
		if e.network.Contains(addr) {
			whole := addr.As16()
			inner, _ := netip.AddrFromSlice(whole[e.at : e.at+4])
			return inner
		}
	}
	return addr
}

// carrierNetwork is what providers use between them and their customers.
var carrierNetwork = netip.MustParsePrefix("100.64.0.0/10")

// publicAddress is stricter than allowedAddress: it also refuses home networks.
func publicAddress(addr netip.Addr, allowLoopback bool) bool {
	addr = effective(addr)
	return allowedAddress(addr, allowLoopback) && !addr.IsPrivate() && !carrierNetwork.Contains(addr)
}

// PublicClient returns a client for addresses that strangers chose, such as those of station pictures. It connects only
// to the internet. Otherwise, showing search results could press buttons on devices at home. allowLoopback is for
// tests.
func PublicClient(allowLoopback bool) *http.Client {
	return guardedClient(guardedDialer(publicAddress, allowLoopback))
}

// ClientFor returns a client for one address that a device at home reported, such as that of a cover, and for its
// redirects. foreign means that strangers chose the address. See trail.
func ClientFor(foreign, allowLoopback bool) *http.Client {
	way, dial := newTrail(foreign), stationDialer(allowLoopback)
	return guardedClient(func(ctx context.Context, network, address string) (net.Conn, error) {
		return dial(withTrail(ctx, way), network, address)
	})
}

func guardedClient(dial func(ctx context.Context, network, address string) (net.Conn, error)) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 nil, // The address check only works for direct connections.
			DialContext:           dial,
			TLSHandshakeTimeout:   dialTimeout,
			ResponseHeaderTimeout: silenceTimeout,
			// The default is 10 MB.
			MaxResponseHeaderBytes: maxHeaderSize,
			DisableKeepAlives:      true,
		},
		CheckRedirect: checkRedirect,
	}
}

// trail remembers whether strangers decide where a station leads. That is so if they chose its address, and once a
// server on the internet has answered, which can redirect or send a playlist. From then on, only public addresses are
// allowed. Otherwise, a station could use yamusi to send commands to receivers and other devices at home, because many
// need no more than a request for an address.
//
// A trail lasts from the station's address to its sound. FFmpeg opens the addresses of HLS by itself, so each of its runs
// has one trail for all requests: see proxy. A public address in a playlist at home therefore closes the way to other
// addresses at home, because nobody can tell anymore who named them.
type trail struct{ foreign atomic.Bool }

type trailKey struct{}

func newTrail(foreign bool) *trail {
	t := &trail{}
	t.foreign.Store(foreign)
	return t
}

// withTrail makes all connections with the context follow a trail.
func withTrail(ctx context.Context, t *trail) context.Context {
	return context.WithValue(ctx, trailKey{}, t)
}

// stationDialer is guardedDialer for stations. It follows the trail in the context.
func stationDialer(allowLoopback bool) func(ctx context.Context, network, address string) (net.Conn, error) {
	home, internet := guardedDialer(allowedAddress, allowLoopback), guardedDialer(publicAddress, allowLoopback)
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		t, ok := ctx.Value(trailKey{}).(*trail)
		if !ok || t.foreign.Load() {
			return internet(ctx, network, address)
		}
		conn, err := home(ctx, network, address)
		if err != nil {
			return nil, err
		}
		if remote, err := netip.ParseAddrPort(conn.RemoteAddr().String()); err != nil || publicAddress(remote.Addr(), allowLoopback) {
			t.foreign.Store(true)
		}
		return conn, nil
	}
}

// guardedDialer connects only to allowed addresses. It checks the address that the system is about to
// connect to, after the name was looked up, so a name can't change its meaning in between.
func guardedDialer(allowed func(addr netip.Addr, allowLoopback bool) bool, allowLoopback bool) func(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{
		Timeout: dialTimeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			target, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("%w: %w", ErrStationAddress, err)
			}
			if !allowed(target.Addr(), allowLoopback) {
				return ErrStationAddress
			}
			return nil
		},
	}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dialer.DialContext(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return &impatientConn{Conn: conn}, nil
	}
}

// impatientConn fails when nothing arrives for a while.
type impatientConn struct{ net.Conn }

func (c *impatientConn) Read(p []byte) (int, error) {
	if err := c.SetReadDeadline(time.Now().Add(silenceTimeout)); err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}

// shoutcastConn makes old SHOUTcast servers readable. They answer "ICY 200 OK" where HTTP has a
// version, which Go's client refuses.
type shoutcastConn struct {
	net.Conn
	reader io.Reader
}

const (
	shoutcastGreeting = "ICY "
	httpGreeting      = "HTTP/1.0 "
)

func (c *shoutcastConn) Read(p []byte) (int, error) {
	if c.reader == nil {
		c.reader = c.Conn
		head := make([]byte, len(shoutcastGreeting))
		n, err := io.ReadFull(c.Conn, head)
		if err != nil && n == 0 {
			return 0, err
		}
		if string(head[:n]) == shoutcastGreeting {
			c.reader = io.MultiReader(strings.NewReader(httpGreeting), c.Conn)
		} else {
			c.reader = io.MultiReader(bytes.NewReader(head[:n]), c.Conn)
		}
	}
	return c.reader.Read(p)
}
