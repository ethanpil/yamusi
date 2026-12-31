package house

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// device is a known receiver with its connection and its live state.
type device struct {
	id string
	// turn is held during each request: receivers misbehave when they get several at once.
	turn token
	// reading is held during a full look, so that the one that began last is also stored last.
	reading token
	// claim is held by the action that changes the receiver.
	claim token
	// sounding is held while a sound setting is sent.
	sounding token
	kick     chan struct{}
	// ctx ends when the receiver is forgotten.
	ctx    context.Context
	cancel context.CancelFunc

	// House.mu guards the rest.
	saved store.Receiver
	// host is the address with the port, if it isn't the usual one. ip is without.
	host, ip string
	client   *yxc.Client
	// transport is nil until the receiver's UPnP service was found. looked is true after a search for it.
	transport *upnp.Transport
	service   upnp.Service
	looked    bool
	// locating is the host at which a search for it runs.
	locating string
	features *yxc.Features
	names    yxc.Names

	online     bool
	problem    string
	lastAnswer time.Time
	polled     time.Time
	failures   int
	busy       bool
	// lost is set when a connection failed: another device may have the address since.
	lost bool
	live live
	// art is the last cover that was fetched.
	art Picture
	due due
	// presetResult is what became of the last request to store or play a preset.
	presetResult *yxc.PresetControl
	// sounds counts the changes of sound settings, by zone and control, so that only the latest is sent.
	sounds map[string]int
	// sending is closed when the volume of a zone arrived. volumeError is the last outcome.
	sending     map[string]chan struct{}
	volumeError map[string]error
}

// live is what a receiver does now. Everything it points to stays as it is once stored.
type live struct {
	zones map[string]zoneState
	funcs *yxc.FuncStatus
	dist  *yxc.DistributionInfo
	play  *yxc.PlayInfo
	// playAt is when play was read, and playAsked when the receiver was asked for it.
	playAt, playAsked time.Time
	media             pushed
	tuner             *yxc.TunerPlayInfo
	// playError is why the network player failed, until it plays again, and playErrorAt when it said so.
	playError   string
	playErrorAt time.Time
}

// keepError takes over why the player failed before, unless it plays again. An answer that was on its way when the error
// came says nothing about that. Otherwise, the stop would look as if somebody had used the remote.
func (l *live) keepError(old live) {
	l.playError, l.playErrorAt = old.playError, old.playErrorAt
	if l.play.Playback == yxc.PlaybackPlay && l.playAsked.After(old.playErrorAt) {
		l.playError = ""
	}
}

type zoneState struct {
	status *yxc.ZoneStatus
	// own is the input the zone had before party mode.
	own string
	// revision changes with every value, so that an answer that was overtaken can be told.
	revision int
	// wanted is a raw volume on its way to the receiver. People see it at once.
	wanted *int
}

// pushed is what the receiver's UPnP service reports about music that was sent to it.
type pushed struct {
	uri      string
	state    upnp.TransportState
	position *time.Duration
	duration time.Duration
	at       time.Time
}

// due is what to read next, because an event said that it changed.
type due struct {
	all, play, tuner bool
	zones            []string
}

func (h *House) newDevice(saved store.Receiver) *device {
	d := &device{
		id: saved.ID, turn: newToken(), reading: newToken(), claim: newToken(), sounding: newToken(), kick: make(chan struct{}, 1), saved: saved,
		problem: "Connecting…", live: live{zones: map[string]zoneState{}},
		sending: map[string]chan struct{}{}, volumeError: map[string]error{}, sounds: map[string]int{},
	}
	d.ctx, d.cancel = context.WithCancel(h.base)
	if saved.Features != "" {
		features, err := yxc.ParseFeatures([]byte(saved.Features))
		if err != nil {
			h.log.Warn("the saved report of a receiver is damaged", "receiver", saved.ID, "error", err)
		} else {
			d.features = features
		}
	}
	h.setHost(d, saved.Host)
	return d
}

// setHost connects to another address. Callers hold mu, or the only reference.
func (h *House) setHost(d *device, host string) {
	d.host, d.ip = host, host
	if ip, _, err := net.SplitHostPort(host); err == nil {
		d.ip = ip
	}
	d.client, d.transport, d.service, d.looked = h.newClient(host), nil, upnp.Service{}, false
	d.locating, d.failures = "", 0
}

// dialTimeout is short, because a receiver that is on accepts connections at once, even when it is busy.
const dialTimeout = 3 * time.Second

func (h *House) newClient(host string) *yxc.Client {
	options := []yxc.Option{yxc.WithTransport(&http.Transport{
		// Like the client's own: no proxy, and no connection that is used again.
		DisableKeepAlives: true,
		DialContext:       (&net.Dialer{Timeout: dialTimeout}).DialContext,
	})}
	if h.options.Events != nil {
		options = append(options, yxc.WithEventPort(h.options.Events.Port()))
	}
	return yxc.New(host, options...)
}

// whole is for what a receiver still works on after somebody gave up: it ends only with the house.
func (h *House) whole(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(h.base, cancel)
	return ctx, func() { stop(); cancel() }
}

// request sends one request, after the ones before it. If ctx ends, it isn't sent anymore, but what was sent gets its answer.
func (h *House) request(ctx context.Context, d *device, send func(context.Context, *yxc.Client) error) error {
	if err := d.turn.take(ctx); err != nil {
		return err
	}
	defer d.turn.release()
	leave, err := h.enter()
	if err != nil {
		return err // The receiver isn't offline, so there is nothing to note.
	}
	defer leave()
	h.mu.Lock()
	client := d.client
	h.mu.Unlock()
	ctx, end := h.whole(ctx)
	defer end()
	err = send(ctx, client)
	h.note(ctx, d, client, err)
	return err
}

// ask is request for an answer.
func ask[T any](ctx context.Context, h *House, d *device, get func(*yxc.Client, context.Context) (T, error)) (T, error) {
	var answer T
	err := h.request(ctx, d, func(ctx context.Context, c *yxc.Client) (err error) {
		answer, err = get(c, ctx)
		return err
	})
	return answer, err
}

// push sends one request to the UPnP service. It takes the same turn.
func (h *House) push(ctx context.Context, d *device, send func(context.Context, *upnp.Transport) error) error {
	if err := d.turn.take(ctx); err != nil {
		return err
	}
	defer d.turn.release()
	leave, err := h.enter()
	if err != nil {
		return err
	}
	defer leave()
	h.mu.Lock()
	transport := d.transport
	h.mu.Unlock()
	if transport == nil {
		return upnp.ErrNoTransport
	}
	ctx, end := h.whole(ctx)
	defer end()
	return send(ctx, transport)
}

// note keeps track of whether the receiver answers.
func (h *House) note(ctx context.Context, d *device, client *yxc.Client, err error) {
	if err != nil && ctx.Err() != nil {
		return // The program ends.
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.client != client {
		return // It has another address by now.
	}
	if !errors.Is(err, yxc.ErrUnreachable) {
		d.failures, d.lastAnswer = 0, h.now()
		return
	}
	d.failures++
	d.lost = d.lost || isGone(err)
	if !d.online {
		return
	}
	// A receiver that takes connections but doesn't answer is probably reading a menu.
	if gone := isGone(err) && d.failures >= 2; gone || h.now().Sub(d.lastAnswer) > h.pace.silence {
		h.log.Info("a receiver doesn't answer anymore", "receiver", d.id, "error", err)
		d.online, d.problem = false, problemSilent
		h.changed()
	}
}

const (
	problemSilent   = "This receiver doesn't answer. Check its power and network."
	problemUpdating = "This receiver is updating its firmware."
	problemOther    = "Another device has this receiver's address. Check your network."
	problemNoMusic  = "Can't send music to this receiver. Turn on DMC Control in its network settings."
)

// isGone reports whether a receiver isn't there, as opposed to being busy: it takes no connection, or breaks it.
func isGone(err error) bool {
	if failed, ok := errors.AsType[*net.OpError](err); ok && failed.Op == "dial" {
		return true
	}
	slow, ok := errors.AsType[net.Error](err)
	return !errors.Is(err, context.DeadlineExceeded) && !(ok && slow.Timeout())
}

// read is one full look at a receiver.
func (h *House) read(ctx context.Context, d *device) error {
	if err := d.reading.take(ctx); err != nil {
		return err
	}
	defer d.reading.release()
	h.mu.Lock()
	features, transport := d.features, d.transport
	h.mu.Unlock()
	next, begin := live{zones: map[string]zoneState{}}, h.now()
	on := map[string]bool{}
	for i := range features.Zones {
		key := features.Zones[i].ID
		state, err := h.readZone(ctx, d, key)
		if err != nil {
			return err
		}
		next.zones[key] = state
		if state.status.IsOn() {
			on[state.status.Input] = true
		}
	}
	if features.HasFunc(yxc.FuncPartyMode) {
		// After the zones: see store.
		funcs, err := ask(ctx, h, d, (*yxc.Client).GetFuncStatus)
		if err != nil {
			return err
		}
		next.funcs = funcs
	}
	dist, err := ask(ctx, h, d, (*yxc.Client).GetDistributionInfo)
	if err != nil {
		return err
	}
	next.dist = dist
	if err := h.readPlayer(ctx, d, &next, transport != nil && on[yxc.InputServer]); err != nil {
		return err
	}
	if on[yxc.InputTuner] {
		if tuner, err := ask(ctx, h, d, (*yxc.Client).GetTunerPlayInfo); err == nil {
			next.tuner = tuner
		} else if yxc.ErrorCode(err) == 0 {
			return err
		}
	}
	h.keep(d, next, begin)
	return nil
}

func (h *House) readZone(ctx context.Context, d *device, key string) (zoneState, error) {
	var state zoneState
	err := h.request(ctx, d, func(ctx context.Context, c *yxc.Client) (err error) {
		h.mu.Lock()
		state.revision = d.live.zones[key].revision
		h.mu.Unlock()
		state.status, err = c.GetStatus(ctx, key)
		return err
	})
	return state, err
}

// readPlayer reads what the network player does.
func (h *House) readPlayer(ctx context.Context, d *device, next *live, withMedia bool) error {
	next.playAsked = h.now()
	play, err := ask(ctx, h, d, (*yxc.Client).GetPlayInfo)
	if err != nil {
		return err
	}
	next.play, next.playAt = play, h.now()
	if !withMedia {
		return nil
	}
	// These only add detail, so failing is fine.
	err = h.push(ctx, d, func(ctx context.Context, t *upnp.Transport) error {
		position, err := t.GetPositionInfo(ctx)
		if err != nil {
			return err
		}
		next.media = pushed{uri: position.URI, position: position.Position, duration: position.Duration, at: h.now()}
		return nil
	})
	if err == nil {
		err = h.push(ctx, d, func(ctx context.Context, t *upnp.Transport) error {
			info, err := t.GetTransportInfo(ctx)
			if err != nil {
				return err
			}
			next.media.state = info.State
			return nil
		})
	}
	if err != nil {
		h.log.Debug("a receiver didn't say what was sent to it", "receiver", d.id, "error", err)
	}
	return ctx.Err()
}

// keep stores what was read since begin.
func (h *House) keep(d *device, next live, begin time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	old := d.live
	party, wasParty := partyOn(next.funcs), partyOn(old.funcs)
	for key, state := range next.zones {
		was := old.zones[key]
		if was.revision != state.revision {
			next.zones[key] = was // Something newer came in between.
			continue
		}
		state.revision++
		state.wanted = was.wanted
		state.own = was.own
		// In party mode, zones report Main's input. Party mode was read last, so if it ended in the
		// meantime, the inputs may still be from before.
		if key == yxc.ZoneMain || (!party && !wasParty) || was.status == nil && !party {
			state.own = state.status.Input
		}
		next.zones[key] = state
	}
	next.keepError(old)
	d.live, d.polled = next, begin
	back := !d.online
	d.online, d.problem = true, ""
	if d.transport == nil && d.looked {
		d.problem = problemNoMusic
	}
	if wasParty && !party {
		d.due.all = true
		signal(d.kick)
	}
	if back || !next.like(old) {
		h.changed()
	}
}

func partyOn(f *yxc.FuncStatus) bool { return f != nil && f.PartyMode != nil && *f.PartyMode }

// keepZone stores the state of one zone that was just read or set.
func (h *House) keepZone(d *device, key string, status *yxc.ZoneStatus) {
	h.mu.Lock()
	defer h.mu.Unlock()
	was := d.live.zones[key]
	next := zoneState{status: status, own: was.own, revision: was.revision + 1, wanted: was.wanted}
	if key == yxc.ZoneMain || !partyOn(d.live.funcs) {
		next.own = status.Input
	}
	zones := map[string]zoneState{}
	for k, state := range d.live.zones {
		zones[k] = state
	}
	zones[key] = next
	d.live.zones = zones
	if !reflect.DeepEqual(was.status, status) {
		h.changed()
	}
}

// changeZone changes the live state of a zone after a request succeeded, without asking the receiver.
func (h *House) changeZone(d *device, key string, change func(*yxc.ZoneStatus)) {
	h.mu.Lock()
	was := d.live.zones[key].status
	h.mu.Unlock()
	if was == nil {
		return
	}
	next := *was
	change(&next)
	h.keepZone(d, key, &next)
}

// playDrift is how far the position may be from where it should be before it counts as a jump.
const playDrift = 3 * time.Second

// like reports whether nothing changed that people or the player care about. That music went on doesn't
// count.
func (l live) like(o live) bool {
	if len(l.zones) != len(o.zones) {
		return false
	}
	for key, state := range l.zones {
		if was := o.zones[key]; was.own != state.own || !reflect.DeepEqual(was.status, state.status) {
			return false
		}
	}
	return reflect.DeepEqual(l.funcs, o.funcs) && reflect.DeepEqual(l.dist, o.dist) && reflect.DeepEqual(l.tuner, o.tuner) &&
		l.playError == o.playError && l.media.uri == o.media.uri && l.media.state == o.media.state &&
		likePlay(l.play, o.play, l.playAt.Sub(o.playAt))
}

func likePlay(now, was *yxc.PlayInfo, passed time.Duration) bool {
	if now == nil || was == nil {
		return now == was
	}
	a, b := *now, *was
	at, _ := a.Position()
	before, _ := b.Position()
	if a.Playback == yxc.PlaybackPlay {
		before += passed
	}
	a.PlayTime, b.PlayTime = 0, 0
	return reflect.DeepEqual(a, b) && (at-before).Abs() <= playDrift
}

// snapshot is the current world.
func (h *House) snapshot() *world {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.world()
}

// world builds the picture for the planner. Callers hold mu.
func (h *House) world() *world {
	w := &world{owned: maps.Clone(h.owned)}
	for _, d := range h.devices {
		if d.features == nil {
			continue
		}
		r := &receiver{
			id: d.id, name: d.saved.DisplayName(), ip: d.ip, online: d.online, playable: d.transport != nil,
			features: d.features, party: partyOn(d.live.funcs), quiet: true,
		}
		for _, id := range h.memory.Party {
			r.partyIsOurs = r.partyIsOurs || (id == d.id && r.party)
		}
		if dist := d.live.dist; dist != nil && dist.InGroup() {
			r.link = link{role: dist.Role(), group: strings.ToUpper(dist.GroupID), zone: dist.ServerZone}
			for _, c := range dist.Clients {
				r.link.clients = append(r.link.clients, c.IPAddress)
			}
			if r.link.role == yxc.RoleClient {
				r.link.zone, r.link.clients = "", nil
			}
		}
		if play := d.live.play; play != nil {
			r.player, r.quiet = play.Input, play.Playback == yxc.PlaybackStop
		}
		for i := range d.features.Zones {
			f := &d.features.Zones[i]
			state := d.live.zones[f.ID]
			z := zone{id: zoneID(r, f.ID), key: f.ID, features: f, name: d.zoneName(f.ID)}
			z.earlier, z.woken = h.memory.Earlier[z.id], slices.Contains(h.memory.Woken, z.id)
			if s := state.status; s != nil {
				z.on, z.input = s.IsOn(), state.own
				// HDMI-only zones say that they take no part, but Yamaha's manual says that they do while Main is on HDMI.
				z.party = f.ID != yxc.ZoneMain && (s.PartyEnable == nil || *s.PartyEnable || !isMusicZone(f))
			}
			r.zones = append(r.zones, z)
			if z.on && r.isNetwork(z.input) && !r.inParty(&z) {
				// The two answers can disagree for a moment. What the zone says decides.
				r.quiet = r.quiet || r.player != z.input
				r.player = z.input
			}
		}
		w.receivers = append(w.receivers, r)
	}
	return w
}

func (d *device) savedZone(key string) store.Zone {
	for _, z := range d.saved.Zones {
		if z.Key == key {
			return z
		}
	}
	return store.Zone{ID: store.ZoneID(d.id, key), ReceiverID: d.id, Key: key, ReportedName: usualName(key),
		ZoneSettings: store.ZoneSettings{MaxVolume: 100, AnnounceVolume: 30}}
}

func (d *device) zoneName(key string) string { return d.savedZone(key).DisplayName() }

func usualName(key string) string {
	if key == yxc.ZoneMain {
		return "Main"
	}
	return "Zone " + strings.TrimPrefix(key, "zone")
}

// find returns the device of a receiver ID.
func (h *House) find(id string) (*device, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, d := range h.devices {
		if d.id == id {
			return d, nil
		}
	}
	return nil, store.ErrNotFound
}

// findZone returns the device and key of a zone ID.
func (h *House) findZone(id string) (*device, string, error) {
	receiverID, key, _ := strings.Cut(id, ".")
	d, err := h.find(receiverID)
	if err != nil {
		return nil, "", err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.features != nil {
		if _, ok := d.features.Zone(key); ok {
			return d, key, nil
		}
	}
	return nil, "", store.ErrNotFound
}
