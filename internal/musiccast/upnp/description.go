package upnp

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	defaultPort = 80
	// yxcPath is the only version of the API there is.
	yxcPath = "/YamahaExtendedControl/v1"
)

// errNotMusicCast means that a device is something else, such as a TV or an older Yamaha receiver.
var errNotMusicCast = errors.New("not a MusicCast device")

// Device is a MusicCast receiver on the network.
type Device struct {
	// Host is the IPv4 address. It can change, so recognize a receiver by its device ID.
	Host string
	// Port is where Yamaha Extended Control answers, normally 80.
	Port int
	// Name is the name that people gave the receiver.
	Name  string
	Model string
	// UDN is the UPnP ID. It is empty if the receiver's description couldn't be read.
	UDN string
	// AVTransport is where the receiver takes music addresses. It is the zero Service if the
	// description couldn't be read: the receiver can be controlled, but can't be sent music.
	AVTransport Service
}

// Service is where a UPnP service takes requests. The port can change when a receiver restarts.
type Service struct {
	// Type is the full service type with its version.
	Type string
	URL  string
}

// Address returns the host for yxc.New, with the port only if it isn't the usual one.
func (d Device) Address() string {
	if d.Port == defaultPort {
		return d.Host
	}
	return net.JoinHostPort(d.Host, strconv.Itoa(d.Port))
}

// key tells devices apart in one search.
func (d Device) key() string {
	if d.UDN != "" {
		return d.UDN
	}
	return d.Address()
}

// description is the part of a UPnP description that matters here. Names match in any namespace.
type description struct {
	Device deviceXML `xml:"device"`
	Yamaha []struct {
		URLBase     string   `xml:"X_URLBase"`
		ControlURLs []string `xml:"X_serviceList>X_service>X_yxcControlURL"`
	} `xml:"X_device"`
}

type deviceXML struct {
	Type         string       `xml:"deviceType"`
	Name         string       `xml:"friendlyName"`
	Manufacturer string       `xml:"manufacturer"`
	Model        string       `xml:"modelName"`
	UDN          string       `xml:"UDN"`
	Services     []serviceXML `xml:"serviceList>service"`
	Devices      []deviceXML  `xml:"deviceList>device"`
}

type serviceXML struct {
	Type       string `xml:"serviceType"`
	ControlURL string `xml:"controlURL"`
}

// fetchDevice reads the description at location.
func (f *Finder) fetchDevice(ctx context.Context, location *url.URL) (Device, error) {
	limited, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(limited, http.MethodGet, location.String(), nil)
	if err != nil {
		return Device{}, fmt.Errorf("read the description at %s: %w", location, err)
	}
	status, body, err := send(f.http, req)
	if err != nil {
		return Device{}, fmt.Errorf("read the description: %w", err)
	}
	if status != http.StatusOK {
		return Device{}, fmt.Errorf("read the description at %s: %w: HTTP status %d", location, yxc.ErrBadAnswer, status)
	}
	device, err := parseDescription(body, location)
	if err != nil {
		return Device{}, fmt.Errorf("read the description at %s: %w", location, err)
	}
	return device, nil
}

// parseDescription reads a description that came from location.
func parseDescription(data []byte, location *url.URL) (Device, error) {
	data, err := cleanXML(data)
	if err != nil {
		return Device{}, fmt.Errorf("%w: %w", yxc.ErrBadAnswer, err)
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = anyCharset
	var d description
	if err := decoder.Decode(&d); err != nil {
		return Device{}, fmt.Errorf("%w: %w", yxc.ErrBadAnswer, err)
	}
	renderer := d.Device.renderer()
	if renderer == nil || !d.isMusicCast(renderer) {
		return Device{}, errNotMusicCast
	}
	return Device{
		Host:        location.Hostname(),
		Port:        d.port(),
		Name:        strings.TrimSpace(renderer.Name),
		Model:       strings.TrimSpace(renderer.Model),
		UDN:         strings.TrimSpace(renderer.UDN),
		AVTransport: renderer.avTransport(location),
	}, nil
}

// renderer finds the device that plays media, which can be inside another one.
func (d *deviceXML) renderer() *deviceXML {
	if strings.Contains(d.Type, ":device:MediaRenderer:") {
		return d
	}
	for i := range d.Devices {
		if found := d.Devices[i].renderer(); found != nil {
			return found
		}
	}
	return nil
}

func (d *description) isMusicCast(renderer *deviceXML) bool {
	if !strings.Contains(strings.ToLower(renderer.Manufacturer), "yamaha") {
		return false
	}
	for _, y := range d.Yamaha {
		for _, path := range y.ControlURLs {
			if strings.TrimRight(strings.TrimSpace(path), "/") == yxcPath {
				return true
			}
		}
	}
	return false
}

// port returns the port of the first usable X_URLBase. Its host is ignored: the address that answered
// is certain to work.
func (d *description) port() int {
	for _, y := range d.Yamaha {
		base, err := url.Parse(strings.TrimSpace(y.URLBase))
		if err != nil {
			continue
		}
		if port, err := strconv.ParseUint(base.Port(), 10, 16); err == nil && port != 0 {
			return int(port)
		}
	}
	return defaultPort
}

func (d *deviceXML) avTransport(location *url.URL) Service {
	for _, s := range d.Services {
		kind := strings.TrimSpace(s.Type)
		if !strings.Contains(kind, ":service:AVTransport:") {
			continue
		}
		control, err := location.Parse(strings.TrimSpace(s.ControlURL))
		// Requests go only to the device that sent the description.
		if err != nil || control.Scheme != "http" || control.Hostname() != location.Hostname() {
			continue
		}
		return Service{Type: kind, URL: control.String()}
	}
	return Service{}
}
