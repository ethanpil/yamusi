package sim

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

const (
	// SSDPAddr is where devices on a network wait for searches.
	SSDPAddr = "239.255.255.250:1900"

	rendererType = "urn:schemas-upnp-org:device:MediaRenderer:1"
)

// listenSSDP joins the group if the address is one. Several receivers can share it.
func listenSSDP(address string) (*net.UDPConn, error) {
	addr, err := netip.ParseAddrPort(address)
	if err != nil {
		return nil, fmt.Errorf("SSDP address: %w", err)
	}
	if addr.Addr().IsMulticast() {
		return net.ListenMulticastUDP("udp", nil, net.UDPAddrFromAddrPort(addr))
	}
	return net.ListenUDP("udp", net.UDPAddrFromAddrPort(addr))
}

// answerSearches runs until the socket is closed.
func (r *Receiver) answerSearches() {
	packet := make([]byte, 2048)
	for {
		n, from, err := r.ssdp.ReadFromUDPAddrPort(packet)
		if err != nil {
			if r.ctx.Err() != nil {
				return
			}
			continue
		}
		target, ok := r.searchTarget(packet[:n])
		if !ok || !r.isOnline() {
			continue
		}
		_, _ = r.udp.WriteToUDPAddrPort(r.searchAnswer(target), from)
	}
}

// searchTarget returns what a search looks for if this receiver is one.
func (r *Receiver) searchTarget(packet []byte) (string, bool) {
	req, err := http.ReadRequest(bufio.NewReader(bytes.NewReader(packet)))
	if err != nil || req.Method != "M-SEARCH" || !strings.Contains(req.Header.Get("Man"), "ssdp:discover") {
		return "", false
	}
	switch target := req.Header.Get("St"); target {
	case "ssdp:all":
		return rendererType, true
	case rendererType, "upnp:rootdevice", r.uuid():
		return target, true
	default:
		return "", false
	}
}

func (r *Receiver) searchAnswer(target string) []byte {
	name := r.uuid()
	if target != name {
		name += "::" + target
	}
	return fmt.Appendf(nil, "HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nEXT:\r\nLOCATION: %s\r\n"+
		"SERVER: Network_Module/1.0 UPnP/1.0 MusicCast-Simulator/1.0\r\nST: %s\r\nUSN: %s\r\n\r\n",
		r.Location(), target, name)
}
