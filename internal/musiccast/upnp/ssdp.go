package upnp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ssdpPort = 1900
	// searchRounds repeats each search, because Wi-Fi loses multicast packets often.
	searchRounds = 3
	// maxDelay is the MX header: how many seconds devices may spread their answers over. 1 is the
	// least that the standard allows.
	maxDelay = 1
	// maxPacket is the largest possible UDP packet. Windows fails reads that don't fit.
	maxPacket = 64 << 10
)

var ssdpGroup = &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: ssdpPort}

// searchTargets asks for both versions. A device of version 2 should answer to 1 as well, but not
// every device does.
var searchTargets = []string{
	"urn:schemas-upnp-org:device:MediaRenderer:1",
	"urn:schemas-upnp-org:device:MediaRenderer:2",
}

// networkInterface is an interface with the address to search from.
type networkInterface struct {
	net.Interface
	addr netip.Addr
}

// homeInterfaces returns the interfaces that can lead to receivers: active ones with IPv4 and
// multicast, but no loopback and no VPN tunnels.
func homeInterfaces() ([]networkInterface, error) {
	all, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}
	const needed, unwanted = net.FlagUp | net.FlagMulticast, net.FlagLoopback | net.FlagPointToPoint
	var out []networkInterface
	for _, i := range all {
		if i.Flags&needed != needed || i.Flags&unwanted != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue // It disappeared since it was listed.
		}
		if addr, ok := firstIPv4(addrs); ok {
			out = append(out, networkInterface{i, addr})
		}
	}
	return out, nil
}

func firstIPv4(addrs []net.Addr) (netip.Addr, bool) {
	for _, a := range addrs {
		if prefix, err := netip.ParsePrefix(a.String()); err == nil && prefix.Addr().Is4() {
			return prefix.Addr(), true
		}
	}
	return netip.Addr{}, false
}

func searchMessage(host, target string) []byte {
	return []byte("M-SEARCH * HTTP/1.1\r\n" +
		"HOST: " + host + "\r\n" +
		"MAN: \"ssdp:discover\"\r\n" +
		"MX: " + strconv.Itoa(maxDelay) + "\r\n" +
		"ST: " + target + "\r\n\r\n")
}

// searchFor sends searches to an address and passes on every location that comes back, until ctx
// ends. wait is how long that will be. It returns an error only if it couldn't search.
func searchFor(ctx context.Context, conn *net.UDPConn, to *net.UDPAddr, wait time.Duration, log *slog.Logger, found func(netip.Addr, *url.URL)) error {
	if err := sendRound(conn, to); err != nil {
		return err
	}
	var resends sync.WaitGroup
	defer resends.Wait()
	resends.Go(func() {
		// Spread out, because losses come in bursts. The last answers still need their delay.
		pause := max((wait-maxDelay*time.Second)/searchRounds, 100*time.Millisecond)
		for range searchRounds - 1 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(pause):
			}
			if err := sendRound(conn, to); err != nil {
				log.Debug("repeating a search for receivers failed", "error", err)
			}
		}
	})
	return readPackets(ctx, conn, func(from netip.Addr, packet []byte) {
		start, header, err := parseSSDP(packet)
		if err != nil || !strings.HasPrefix(start, "HTTP/") {
			return
		}
		if location, err := locationFrom(header, from); err == nil {
			found(from, location)
		}
	})
}

func sendRound(conn *net.UDPConn, to *net.UDPAddr) error {
	for _, target := range searchTargets {
		if _, err := conn.WriteToUDP(searchMessage(to.String(), target), to); err != nil {
			return fmt.Errorf("search for receivers: %w", err)
		}
	}
	return nil
}

// readPackets passes on every packet until ctx ends.
func readPackets(ctx context.Context, conn *net.UDPConn, handle func(from netip.Addr, packet []byte)) error {
	// The past deadline wakes up a read that waits.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()
	buffer := make([]byte, maxPacket)
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buffer)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return fmt.Errorf("listen for receivers: %w", err)
		}
		handle(from.Addr().Unmap(), buffer[:n])
	}
}

// parseSSDP splits a packet into its first line and its header. Some devices leave out the empty line
// at the end.
func parseSSDP(packet []byte) (start string, header textproto.MIMEHeader, err error) {
	r := textproto.NewReader(bufio.NewReader(bytes.NewReader(packet)))
	if start, err = r.ReadLine(); err != nil {
		return "", nil, fmt.Errorf("read an SSDP packet: %w", err)
	}
	header, err = r.ReadMIMEHeader()
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", nil, fmt.Errorf("read an SSDP packet: %w", err)
	}
	return start, header, nil
}

var errBadLocation = errors.New("the location isn't on the device that sent it")

// locationFrom returns the address of the description. It has to be on the sender itself, or any
// device could make yamusi send requests to other servers.
func locationFrom(header textproto.MIMEHeader, from netip.Addr) (*url.URL, error) {
	location, err := url.Parse(strings.TrimSpace(header.Get("Location")))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errBadLocation, err)
	}
	host, err := netip.ParseAddr(location.Hostname())
	if err != nil || host != from || location.Scheme != "http" || location.User != nil {
		return nil, errBadLocation
	}
	return location, nil
}
