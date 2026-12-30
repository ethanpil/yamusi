// Package sim runs fake MusicCast receivers for tests and for trying yamusi without hardware.
//
// A Receiver answers Yamaha Extended Control and UPnP AVTransport requests over HTTP, sends UDP
// events, and really fetches the media it is told to play. What it can do comes from the captured
// reports in fixtures. How it behaves follows docs/musiccast-notes.md. Where nobody knows what real
// receivers do, it picks the behavior that is harder on a controller, and a comment says so.
//
// All receivers of a process are on one imaginary network, so that they can be linked.
package sim

import (
	"context"
	"embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// Fixtures that Options takes.
const (
	RXA6A  = "rx-a6a"
	RXS602 = "rx-s602"
)

const defaultEventExpiry = 10 * time.Minute

//go:embed fixtures/*.json
var fixtures embed.FS

// maxSampleRates holds the highest rate in Hz of WAV and FLAC that each model plays.
var maxSampleRates = map[string]int{RXA6A: 384_000, RXS602: 192_000}

var deviceIDPattern = regexp.MustCompile(`^[0-9A-Fa-f]{12}$`)

// Options describes a receiver. Only Fixture is required.
type Options struct {
	// Fixture is the model, RXA6A or RXS602.
	Fixture string
	// Name is what the receiver calls itself on the network. The default is the model name.
	Name string
	// ZoneNames replaces the names of zones, by zone ID.
	ZoneNames map[string]string
	// DeviceID is 12 hexadecimal digits. Several receivers of one model need different ones.
	DeviceID string
	// Addr is the address to listen on. The default is 127.0.0.1 with a free port. Linked receivers
	// refer to each other by address without a port, so give each its own, such as "127.0.0.2:0".
	Addr string
	// Speed makes music and sleep timers run this many times faster. The default is 1.
	Speed float64
	// PowerOnDelay is how long a zone needs to wake up. It isn't affected by Speed.
	PowerOnDelay time.Duration
	// StartDelay is how long music takes to start after its first bytes arrived. It isn't affected by
	// Speed.
	StartDelay time.Duration
	// BuildDelay is how long linking takes. It isn't affected by Speed.
	BuildDelay time.Duration
	// EventExpiry is how long a client gets events after its last request. The default is 10 minutes,
	// like on real receivers. It isn't affected by Speed.
	EventExpiry time.Duration
	// SSDP is the address to answer searches on, normally SSDPAddr. Empty means that the receiver
	// can't be discovered.
	SSDP string
	// Unlinkable are inputs that linked receivers can't hear, besides those of the fixture.
	Unlinkable []string
	// Quirks holds the misbehavior to start with.
	Quirks Quirks
}

// Quirks makes a receiver misbehave. In the counts, a negative number means "always".
type Quirks struct {
	// Delay holds back every answer.
	Delay time.Duration
	// DropEvents loses all events.
	DropEvents bool
	// RefusePause refuses to pause pushed music.
	RefusePause bool
	// RestartOnResume starts pushed music from the beginning when it should go on after a pause.
	RestartOnResume bool
	// IgnoreSeek accepts requests to seek, but goes on where it is.
	IgnoreSeek bool
	// DropNext forgets the next item at the end of this many tracks and stops instead.
	DropNext int
	// FailLinks makes this many attempts to link receivers fail after they were accepted.
	FailLinks int
	// IgnoreStore accepts requests to store presets of the network player, but stores nothing.
	IgnoreStore bool
	// IgnorePlay accepts this many requests to play pushed music, but plays nothing, like the first one
	// after standby sometimes does.
	IgnorePlay int
	// HideLeader makes this many answers of a leader say that its role is "none", as Yamaha warns.
	HideLeader int
	// UnlinkOnInputChange ends a group when the leader changes its input. By Yamaha's documents the group
	// lives on, but nobody has tried it with all models.
	UnlinkOnInputChange bool
}

// take uses up one of the counted failures.
func take(count *int) bool {
	if *count == 0 {
		return false
	}
	if *count > 0 {
		*count--
	}
	return true
}

// Receiver is a running fake receiver. The lock of the network protects everything that changes.
type Receiver struct {
	options    Options
	features   *yxc.Features
	device     map[string]any
	deviceID   string
	sampleRate int

	addr     netip.AddrPort
	server   *http.Server
	udp      *net.UDPConn
	ssdp     *net.UDPConn
	outbox   chan packet
	ctx      context.Context
	cancel   context.CancelFunc
	routines sync.WaitGroup
	closing  sync.Once

	closed    bool
	offline   bool
	quirks    Quirks
	refusals  map[string]*refusal
	zones     []*zone
	party     bool
	partyMute bool
	player    player
	transport transport
	stored    stored
	// menus holds the way to the open folder of each input. listed is the input that was listed last,
	// in whose menu setListControl moves.
	menus  map[string][]int
	listed string
	tuner  tuner
	link   link

	subscribers map[netip.Addr]subscriber
	pending     map[string]map[string]any
	calls       []Call
	media       []*MediaRequest
	parallel    int
	maxParallel int
}

// New starts a receiver. Call Close when done.
func New(options Options) (*Receiver, error) {
	r, err := build(options)
	if err != nil {
		return nil, fmt.Errorf("simulated receiver: %w", err)
	}
	if err := r.listen(); err != nil {
		r.cancel()
		return nil, fmt.Errorf("simulated receiver: %w", err)
	}
	lan.join(r)
	r.serve()
	return r, nil
}

// withoutLinks changes a report so that linked receivers can't hear some inputs.
func withoutLinks(report []byte, inputs []string) ([]byte, error) {
	if len(inputs) == 0 {
		return report, nil
	}
	var features map[string]any
	if err := json.Unmarshal(report, &features); err != nil {
		return nil, err
	}
	system, _ := features["system"].(map[string]any)
	list, _ := system["input_list"].([]any)
	for _, one := range list {
		if input, ok := one.(map[string]any); ok && slices.ContainsFunc(inputs, func(id string) bool { return input["id"] == id }) {
			input["distribution_enable"] = false
		}
	}
	return json.Marshal(features)
}

func build(options Options) (*Receiver, error) {
	report, err := fixtures.ReadFile("fixtures/" + options.Fixture + ".features.json")
	if err != nil {
		return nil, fmt.Errorf("unknown fixture %q", options.Fixture)
	}
	if report, err = withoutLinks(report, options.Unlinkable); err != nil {
		return nil, fmt.Errorf("change the features: %w", err)
	}
	features, err := yxc.ParseFeatures(report)
	if err != nil {
		return nil, fmt.Errorf("read the features: %w", err)
	}
	info, err := fixtures.ReadFile("fixtures/" + options.Fixture + ".device.json")
	if err != nil {
		return nil, err
	}
	var device map[string]any
	if err := json.Unmarshal(info, &device); err != nil {
		return nil, fmt.Errorf("read the device information: %w", err)
	}
	if options, err = withDefaults(options, device); err != nil {
		return nil, err
	}
	device["device_id"] = strings.ToUpper(options.DeviceID)
	ctx, cancel := context.WithCancel(context.Background())
	r := &Receiver{
		options:     options,
		features:    features,
		device:      device,
		deviceID:    strings.ToLower(options.DeviceID),
		sampleRate:  maxSampleRates[options.Fixture],
		outbox:      make(chan packet, 256),
		ctx:         ctx,
		cancel:      cancel,
		quirks:      options.Quirks,
		refusals:    map[string]*refusal{},
		player:      newPlayer(),
		stored:      newStored(features),
		menus:       map[string][]int{},
		tuner:       newTuner(features),
		subscribers: map[netip.Addr]subscriber{},
		pending:     map[string]map[string]any{},
	}
	for i := range features.Zones {
		r.zones = append(r.zones, newZone(features, &features.Zones[i]))
	}
	return r, nil
}

func withDefaults(o Options, device map[string]any) (Options, error) {
	if o.DeviceID == "" {
		o.DeviceID, _ = device["device_id"].(string)
	}
	if !deviceIDPattern.MatchString(o.DeviceID) {
		return o, fmt.Errorf("device ID %q isn't 12 hexadecimal digits", o.DeviceID)
	}
	if o.Name == "" {
		o.Name, _ = device["model_name"].(string)
	}
	if o.Addr == "" {
		o.Addr = "127.0.0.1:0"
	}
	if o.Speed < 0 {
		return o, errors.New("the speed is negative")
	}
	if o.Speed == 0 {
		o.Speed = 1
	}
	if o.EventExpiry == 0 {
		o.EventExpiry = defaultEventExpiry
	}
	return o, nil
}

// listen opens all sockets, or none.
func (r *Receiver) listen() (err error) {
	var config net.ListenConfig
	tcp, err := config.Listen(r.ctx, "tcp", r.options.Addr)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tcp.Close()
		}
	}()
	r.addr = tcp.Addr().(*net.TCPAddr).AddrPort()
	if r.addr.Addr().IsUnspecified() {
		return errors.New("the address must be one that others can reach, not all addresses")
	}
	r.udp, err = net.ListenUDP("udp", net.UDPAddrFromAddrPort(netip.AddrPortFrom(r.addr.Addr(), 0)))
	if err != nil {
		return err
	}
	if r.options.SSDP != "" {
		if r.ssdp, err = listenSSDP(r.options.SSDP); err != nil {
			_ = r.udp.Close()
			return err
		}
	}
	r.server = &http.Server{
		Handler:           http.HandlerFunc(r.handle),
		ReadHeaderTimeout: 10 * time.Second,
		// A test that goes offline breaks connections on purpose. That isn't worth a log line.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	// Real receivers close connections, too.
	r.server.SetKeepAlivesEnabled(false)
	r.routines.Go(func() { _ = r.server.Serve(tcp) })
	return nil
}

func (r *Receiver) serve() {
	r.routines.Go(r.sendEvents)
	r.routines.Go(r.reportPlayTime)
	if r.ssdp != nil {
		r.routines.Go(r.answerSearches)
	}
}

// Close stops the receiver and waits until nothing of it runs anymore, including answers in progress.
func (r *Receiver) Close() {
	r.closing.Do(func() {
		r.do(func() {
			r.loseNetwork()
			for _, z := range r.zones {
				z.sleep.stop()
				z.waking.stop()
			}
			r.closed = true
		})
		lan.leave(r)
		r.cancel()
		_ = r.server.Close()
		_ = r.udp.Close()
		if r.ssdp != nil {
			_ = r.ssdp.Close()
		}
	})
	r.routines.Wait()
}

// Addr returns host and port, which is what yxc.New takes.
func (r *Receiver) Addr() string { return r.addr.String() }

// Host returns the IP address, which is what linking receivers takes.
func (r *Receiver) Host() string { return r.addr.Addr().String() }

// DeviceID returns the ID in lowercase.
func (r *Receiver) DeviceID() string { return r.deviceID }

// Location returns the address of the UPnP description.
func (r *Receiver) Location() string { return "http://" + r.Addr() + descriptionPath }

// ChangeQuirks changes how the receiver misbehaves from now on.
func (r *Receiver) ChangeQuirks(change func(*Quirks)) {
	r.do(func() { change(&r.quirks) })
}

// Refuse makes the next requests to an endpoint fail with a code. Endpoints are written like in
// Call.Endpoint, such as "main/setPower" or "AVTransport/Play". A negative count means "always", and
// 0 ends it.
func (r *Receiver) Refuse(endpoint string, code yxc.Code, times int) {
	r.do(func() { r.refusals[endpoint] = &refusal{code: code, times: times} })
}

type refusal struct {
	code  yxc.Code
	times int
}

// SetOffline pulls the network cable or puts it back. Without network, connections break, music from
// the network stops, and the receiver drops out of its group.
func (r *Receiver) SetOffline(offline bool) {
	r.do(func() {
		if offline {
			r.loseNetwork()
		}
		r.offline = offline
	})
}

func (r *Receiver) loseNetwork() {
	r.stopPlayer()
	r.dropOut()
	clear(r.subscribers)
}
