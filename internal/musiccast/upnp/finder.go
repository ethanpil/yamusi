// Package upnp finds MusicCast receivers on the network and sends them music addresses to play.
//
// Requests fail with yxc.ErrUnreachable, yxc.ErrBadAnswer, or an *ActionError. When the caller's
// context ends, they return only its error.
package upnp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/ipv4"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	// maxLocations limits the descriptions read in one search. A home has far fewer devices.
	maxLocations = 100
	// askWait is how long to wait for a receiver that is asked directly.
	askWait = 2 * time.Second
	// repeatAfter is how long Watch ignores further announcements of the same description. Devices
	// send each of them several times.
	repeatAfter = time.Minute

	descriptionPort = 49154
	descriptionPath = "/MediaRenderer/desc.xml"
)

// ErrNoNetwork means that no network interface can be used to look for receivers.
var ErrNoNetwork = errors.New("no network connection to look for receivers on")

// Finder finds receivers.
type Finder struct {
	log  *slog.Logger
	http *http.Client
	// The rest is fixed, except in tests.
	interfaces      func() ([]networkInterface, error)
	group           *net.UDPAddr
	ssdpPort        int
	descriptionPort int
}

// NewFinder returns a Finder that logs to log.
func NewFinder(log *slog.Logger) *Finder {
	return &Finder{
		log:             log,
		http:            newHTTPClient(),
		interfaces:      homeInterfaces,
		group:           ssdpGroup,
		ssdpPort:        ssdpPort,
		descriptionPort: descriptionPort,
	}
}

// Search asks the whole network for receivers and collects answers for the given time, for which 3
// seconds is a good value. It can take a few seconds more to read the last descriptions. Packets get
// lost, so a missing receiver isn't necessarily gone.
func (f *Finder) Search(ctx context.Context, wait time.Duration) ([]Device, error) {
	interfaces, err := f.interfaces()
	if err != nil {
		return nil, err
	}
	if len(interfaces) == 0 {
		return nil, ErrNoNetwork
	}
	found := &collection{finder: f, locations: map[string]bool{}, devices: map[string]Device{}}
	errs := make([]error, len(interfaces))
	var searches sync.WaitGroup
	for i, from := range interfaces {
		searches.Go(func() {
			errs[i] = f.searchFrom(ctx, from, wait, found)
		})
	}
	searches.Wait()
	found.reads.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// One interface is enough. Others often lead nowhere, such as those of containers.
	if !slices.Contains(errs, nil) {
		return nil, errors.Join(errs...)
	}
	return found.sorted(), nil
}

func (f *Finder) searchFrom(ctx context.Context, from networkInterface, wait time.Duration, found *collection) error {
	conn, err := listenUDP(ctx, netip.AddrPortFrom(from.addr, 0).String())
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := ipv4.NewPacketConn(conn).SetMulticastInterface(&from.Interface); err != nil {
		return fmt.Errorf("search on %s: %w", from.Name, err)
	}
	limited, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	err = searchFor(limited, conn, f.group, wait, f.log, func(_ netip.Addr, location *url.URL) {
		found.add(ctx, location)
	})
	if err != nil {
		f.log.Debug("searching for receivers failed", "interface", from.Name, "error", err)
	}
	return err
}

func listenUDP(ctx context.Context, address string) (*net.UDPConn, error) {
	conn, err := new(net.ListenConfig).ListenPacket(ctx, "udp4", address)
	if err != nil {
		return nil, fmt.Errorf("open a UDP port: %w", err)
	}
	return conn.(*net.UDPConn), nil // ListenPacket returns nothing else for UDP.
}

// collection gathers the devices of one search.
type collection struct {
	finder *Finder
	reads  sync.WaitGroup

	mu        sync.Mutex
	locations map[string]bool
	devices   map[string]Device
}

// add reads a description in the background, unless it is known.
func (c *collection) add(ctx context.Context, location *url.URL) {
	key := location.String()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.locations[key] || len(c.locations) >= maxLocations {
		return
	}
	c.locations[key] = true
	c.reads.Go(func() {
		device, err := c.finder.fetchDevice(ctx, location)
		c.mu.Lock()
		defer c.mu.Unlock()
		switch {
		case err == nil:
			c.devices[device.key()] = device
		case errors.Is(err, errNotMusicCast):
		default:
			// The answer to the next round tries again.
			delete(c.locations, key)
			c.finder.log.Debug("a device didn't describe itself", "error", err)
		}
	})
}

func (c *collection) sorted() []Device {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Device, 0, len(c.devices))
	for _, d := range c.devices {
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Device) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Address(), b.Address()))
	})
	return out
}

// Watch listens for receivers that announce themselves, such as after they are switched on or get a
// new address, until ctx ends. It calls found one at a time, and again for the same receiver when it
// announces itself again later. Announcements get lost, so this only adds to Search.
func (f *Finder) Watch(ctx context.Context, found func(Device)) error {
	interfaces, err := f.interfaces()
	if err != nil {
		return err
	}
	conn, err := f.join(interfaces)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	return f.watch(ctx, conn, found)
}

// join listens to the SSDP group on all interfaces that allow it.
func (f *Finder) join(interfaces []networkInterface) (*net.UDPConn, error) {
	var conn *net.UDPConn
	errs := []error{ErrNoNetwork}
	for _, i := range interfaces {
		var err error
		if conn == nil {
			// Unlike ListenPacket, this shares the port with other UPnP programs on this computer.
			conn, err = net.ListenMulticastUDP("udp4", &i.Interface, f.group)
		} else {
			err = ipv4.NewPacketConn(conn).JoinGroup(&i.Interface, f.group)
		}
		if err != nil {
			f.log.Debug("can't listen for receivers", "interface", i.Name, "error", err)
			errs = append(errs, err)
		}
	}
	if conn == nil {
		return nil, fmt.Errorf("listen for receivers: %w", errors.Join(errs...))
	}
	return conn, nil
}

func (f *Finder) watch(ctx context.Context, conn *net.UDPConn, found func(Device)) error {
	// recent holds when each description was last read.
	recent := map[string]time.Time{}
	return readPackets(ctx, conn, func(from netip.Addr, packet []byte) {
		location, ok := announcedLocation(packet, from)
		if !ok {
			return
		}
		key, now := location.String(), time.Now()
		if last, known := recent[key]; known && now.Sub(last) < repeatAfter {
			return
		}
		device, err := f.fetchDevice(ctx, location)
		if err != nil && !errors.Is(err, errNotMusicCast) {
			f.log.Debug("an announced device didn't describe itself", "error", err)
			return
		}
		for k, last := range recent {
			if now.Sub(last) >= repeatAfter {
				delete(recent, k)
			}
		}
		recent[key] = now
		if err == nil {
			found(device)
		}
	})
}

// announcedLocation returns the location if the packet says that a media renderer is there.
func announcedLocation(packet []byte, from netip.Addr) (*url.URL, bool) {
	start, header, err := parseSSDP(packet)
	if err != nil || !strings.HasPrefix(start, "NOTIFY ") || header.Get("NTS") != "ssdp:alive" ||
		!strings.Contains(header.Get("NT"), ":device:MediaRenderer:") {
		return nil, false
	}
	location, err := locationFrom(header, from)
	return location, err == nil
}

// Describe looks at one receiver, given its IPv4 address or name with an optional port. It works
// where Search doesn't, such as across subnets. It fails if no MusicCast receiver answers there. If
// one answers, but its UPnP description can't be read, the Device has no AVTransport.
//
// It can take about 15 seconds.
func (f *Finder) Describe(ctx context.Context, host string) (Device, error) {
	addr, port, err := resolve(ctx, host)
	if err != nil {
		if ctx.Err() != nil {
			return Device{}, ctx.Err()
		}
		return Device{}, fmt.Errorf("find %q: %w", host, err)
	}
	device := Device{Host: addr.String(), Port: port}
	info, err := yxc.New(device.Address()).GetDeviceInfo(ctx)
	if err != nil {
		return Device{}, err
	}
	device.Name, device.Model = info.Model, info.Model
	described, err := f.locate(ctx, addr, port)
	if ctx.Err() != nil {
		return Device{}, ctx.Err()
	}
	if err != nil {
		f.log.Warn("the receiver can be controlled, but yamusi can't send it music, because its UPnP service wasn't found",
			"host", host, "error", err)
		return device, nil
	}
	return described, nil
}

// resolve turns "host" or "host:port" into an address and a port.
func resolve(ctx context.Context, host string) (netip.Addr, int, error) {
	name, port := host, defaultPort
	if strings.Contains(host, ":") {
		var portText string
		var err error
		if name, portText, err = net.SplitHostPort(host); err != nil {
			return netip.Addr{}, 0, err
		}
		n, err := strconv.ParseUint(portText, 10, 16)
		if err != nil || n == 0 {
			return netip.Addr{}, 0, fmt.Errorf("%q isn't a port", portText)
		}
		port = int(n)
	}
	limited, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(limited, "ip4", name)
	if err != nil {
		return netip.Addr{}, 0, fmt.Errorf("%w: %w", yxc.ErrUnreachable, err)
	}
	return addrs[0].Unmap(), port, nil
}

var errNoDescription = errors.New("no description found")

// locate finds the description of the receiver whose API is at addr and port. Descriptions of
// another API port on the same address belong to another receiver, which happens with simulated ones.
func (f *Finder) locate(ctx context.Context, addr netip.Addr, port int) (Device, error) {
	var errs []error
	try := func(location *url.URL) (Device, bool) {
		device, err := f.fetchDevice(ctx, location)
		if err == nil && device.Port != port {
			err = fmt.Errorf("the description at %s is of another receiver", location)
		}
		if err != nil {
			errs = append(errs, err)
		}
		return device, err == nil
	}
	for _, p := range f.usualPorts(port) {
		host := net.JoinHostPort(addr.String(), strconv.Itoa(p))
		if device, ok := try(&url.URL{Scheme: "http", Host: host, Path: descriptionPath}); ok {
			return device, nil
		}
	}
	locations, err := f.ask(ctx, addr)
	if err != nil {
		errs = append(errs, err)
	}
	for _, location := range locations {
		if device, ok := try(location); ok {
			return device, nil
		}
	}
	return Device{}, fmt.Errorf("%w: %w", errNoDescription, errors.Join(errs...))
}

// usualPorts lists where descriptions normally are. A simulated receiver can have everything on one
// port.
func (f *Finder) usualPorts(yxcPort int) []int {
	if yxcPort == defaultPort {
		return []int{f.descriptionPort}
	}
	return []int{yxcPort, f.descriptionPort}
}

// ask searches at one address and returns the locations of its first answers.
func (f *Finder) ask(ctx context.Context, addr netip.Addr) ([]*url.URL, error) {
	conn, err := listenUDP(ctx, ":0")
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	limited, cancel := context.WithTimeout(ctx, askWait)
	defer cancel()
	to := net.UDPAddrFromAddrPort(netip.AddrPortFrom(addr, uint16(f.ssdpPort)))
	var locations []*url.URL
	err = searchFor(limited, conn, to, askWait, f.log, func(from netip.Addr, location *url.URL) {
		known := slices.ContainsFunc(locations, func(l *url.URL) bool { return *l == *location })
		if from != addr || known || len(locations) >= maxLocations {
			return
		}
		locations = append(locations, location)
		// Answers of other devices on the same address follow at once, if there are any.
		time.AfterFunc(100*time.Millisecond, cancel)
	})
	return locations, err
}
