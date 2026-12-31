package house

import (
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// world is a picture of all receivers at one moment. The planner works on copies of it, so nothing
// in this file talks to a receiver. apply predicts what a step does to it.
type world struct {
	receivers []*receiver
	// owned holds the receivers whose network player has yamusi's music on the server input. It counts
	// as music even while it is paused, which receivers report as stopped.
	owned map[string]bool
	// chosen are the zones that an action is for, also those that can't take part.
	chosen []string
	// over is the receiver whose announcement ended, although it still counts as owned, or "". Zones that hear it have
	// nothing to lose. See finished.
	over string
}

type receiver struct {
	id, name string
	// ip is the address that linking takes.
	ip     string
	online bool
	// busy is true for one that gave no answer in time, but was there a moment ago. It counts as offline for plans, but
	// its zones still play.
	busy bool
	// playable is true when yamusi can send it music.
	playable bool
	features *yxc.Features
	party    bool
	// partyIsOurs is true when yamusi turned party mode on.
	partyIsOurs bool
	link        link
	zones       []zone
	// player is the input of the network player.
	player string
	// quiet is true while the network player is stopped.
	quiet bool
	// cut is set when a step interrupts what the network player plays.
	cut bool
}

// link is how a receiver takes part in a group.
type link struct {
	role  yxc.Role
	group string
	// zone and clients are what a leader knows. clients holds IP addresses.
	zone    string
	clients []string
}

type zone struct {
	id, key, name string
	features      *yxc.ZoneFeatures
	on            bool
	// input is the zone's own one, also in party mode, when receivers report Main's. It is "" if it
	// isn't known.
	input string
	// guessed is true if party mode hid the input until now. Somebody can have changed it with the remote.
	guessed bool
	// earlier is the input the zone had before yamusi linked it, or "".
	earlier string
	// woken is true if yamusi turned the zone on to let it follow Main or another receiver.
	woken bool
	// party is true if the zone takes part in party mode.
	party bool
}

// source is something that zones can hear: an input of a receiver. It is comparable, and the zero
// value is silence.
type source struct{ receiver, input string }

// id is the ID of the stream that a source is.
func (s source) id() string {
	if s == (source{}) {
		return ""
	}
	return s.receiver + "." + s.input
}

func (w *world) clone() *world {
	c := &world{receivers: make([]*receiver, len(w.receivers)), owned: w.owned, chosen: w.chosen, over: w.over}
	for i, r := range w.receivers {
		copied := *r
		copied.zones = slices.Clone(r.zones)
		copied.link.clients = slices.Clone(r.link.clients)
		c.receivers[i] = &copied
	}
	return c
}

// withBusy is the world in which busy receivers answer.
func (w *world) withBusy() *world {
	if !slices.ContainsFunc(w.receivers, func(r *receiver) bool { return r.busy }) {
		return w
	}
	c := w.clone()
	for _, r := range c.receivers {
		r.online = r.online || r.busy
	}
	return c
}

func (w *world) receiver(id string) *receiver {
	for _, r := range w.receivers {
		if r.id == id {
			return r
		}
	}
	return nil
}

// at returns the receiver with an IP address, or nil. One that is offline can have lost its address to another.
func (w *world) at(ip string) *receiver {
	var found *receiver
	for _, r := range w.receivers {
		if r.ip == ip && (found == nil || r.online) {
			found = r
		}
	}
	return found
}

// zone returns a zone and its receiver, or nils.
func (w *world) zone(id string) (*receiver, *zone) {
	for _, r := range w.receivers {
		for i := range r.zones {
			if r.zones[i].id == id {
				return r, &r.zones[i]
			}
		}
	}
	return nil, nil
}

// zoneIDs lists all zones that ok accepts.
func (w *world) zoneIDs(ok func(*receiver, *zone) bool) []string {
	var ids []string
	for _, r := range w.receivers {
		for i := range r.zones {
			if ok(r, &r.zones[i]) {
				ids = append(ids, r.zones[i].id)
			}
		}
	}
	return ids
}

func (r *receiver) zone(key string) *zone {
	for i := range r.zones {
		if r.zones[i].key == key {
			return &r.zones[i]
		}
	}
	return nil
}

func (r *receiver) isNetwork(input string) bool { return r.features.IsNetUSB(input) }

// inParty reports whether a zone plays what Main plays because of party mode.
func (r *receiver) inParty(z *zone) bool {
	main := r.zone(yxc.ZoneMain)
	return r.party && main != nil && z.canParty(main.input)
}

// decides returns the zone whose input a zone plays: Main if it follows that, or else itself.
func (r *receiver) decides(z *zone) *zone {
	if z.on && (r.inParty(z) || z.input == yxc.InputMainSync) {
		return r.zone(yxc.ZoneMain)
	}
	return z
}

// follows reports whether a zone is on and set to play what Main or another receiver sends.
func (r *receiver) follows(z *zone) bool {
	return z.on && (r.inParty(z) || slices.Contains(hidden, z.input))
}

// canParty reports whether party mode brings Main's input to the zone. HDMI-only zones take part only
// with HDMI.
func (z *zone) canParty(mainInput string) bool {
	return z.key != yxc.ZoneMain && z.party && (isMusicZone(z.features) || strings.HasPrefix(mainInput, "hdmi"))
}

// isMusicZone is false for HDMI-only zones, such as Zone 4 of the RX-A6A.
func isMusicZone(f *yxc.ZoneFeatures) bool {
	return slices.ContainsFunc(f.Inputs, func(input string) bool { return !strings.HasPrefix(input, "hdmi") })
}

// leader returns the receiver and zone whose music a client gets, or nils.
func (w *world) leader(client *receiver) (*receiver, *zone) {
	if client.link.role != yxc.RoleClient {
		return nil, nil
	}
	for _, r := range w.receivers {
		if r.online && r.link.role == yxc.RoleServer && strings.EqualFold(r.link.group, client.link.group) &&
			slices.Contains(r.link.clients, client.ip) {
			return r, r.zone(r.link.zone)
		}
	}
	return nil, nil
}

// source follows party mode, main sync, and links to what a zone is on. It doesn't matter whether
// anything plays there.
func (w *world) source(r *receiver, z *zone) source {
	// The limit is for receivers that contradict each other.
	for range 3 * (len(w.receivers) + 1) {
		if z == nil || !r.online || !z.on || z.input == "" && !r.inParty(z) {
			return source{}
		}
		switch {
		case r.inParty(z), z.input == yxc.InputMainSync:
			z = r.zone(yxc.ZoneMain)
		case z.input == yxc.InputMCLink:
			leader, sent := w.leader(r)
			if leader == nil {
				return source{}
			}
			r, z = leader, sent
			if z != nil && !r.linkable(z.input) && z.input != yxc.InputMainSync {
				return source{}
			}
		default:
			return source{r.id, z.input}
		}
	}
	return source{}
}

func (r *receiver) linkable(input string) bool {
	known, ok := r.features.Input(input)
	return ok && known.Linkable
}

// sound is the source of a zone, or nothing if the source is silent.
func (w *world) sound(r *receiver, z *zone) source {
	s := w.source(r, z)
	if s != (source{}) && w.silent(s) {
		return source{}
	}
	return s
}

func (w *world) silent(s source) bool {
	r := w.receiver(s.receiver)
	if !r.isNetwork(s.input) || (s.input == yxc.InputServer && w.owned[s.receiver]) {
		return false
	}
	return r.quiet || r.player != s.input
}

// finished reports whether a source is only what is left of yamusi's music, and nobody else plays there now.
func (w *world) finished(s source) bool {
	return s == source{w.over, yxc.InputServer} && (w.owned[s.receiver] || w.silent(s))
}

// listeners lists the zones that hear a source.
func (w *world) listeners(s source) []string {
	return w.zoneIDs(func(r *receiver, z *zone) bool { return w.sound(r, z) == s })
}

// linked counts the linked clients in the whole house, which startDistribution asks for.
func (w *world) linked() int {
	n := 0
	for _, r := range w.receivers {
		if r.online && r.link.role == yxc.RoleServer {
			n += len(r.link.clients)
		}
	}
	return n
}

// stepKind says what a step does.
type stepKind int

const (
	stepPower stepKind = iota
	stepInput
	stepParty
	stepStop
	stepUnlink
	stepLink
)

// step is one change of the plan. Each is complete in itself: a plan can end after any of them
// without leaving a group half linked.
type step struct {
	kind stepKind
	// receiver is the one that changes, or the leader for links. It is "" to unlink clients whose
	// leader is gone.
	receiver string
	// zones are keys. For stepLink it holds the zone that leads.
	zones []string
	on    bool // stepPower, stepParty
	// theirs, for stepParty, says that party mode isn't yamusi's, so yamusi never ends it by itself.
	theirs bool
	input  string // stepInput
	// quiet, for stepInput, keeps a receiver from going on with what it last played on that input.
	quiet bool
	// joins are the clients that stepLink adds.
	joins []join
	// leaves are the receivers and strangers the addresses that stepUnlink removes. If end is true,
	// nobody is left and the group ends.
	leaves, strangers []string
	end               bool
	// last is for what waits until all steps before it are done, and only happens if one of runner.needs works.
	last bool
}

type join struct {
	receiver string
	zones    []string
	// followers are zones of the same receiver that hear it through Main.
	followers []string
}

// touches lists the receivers that take part in a step.
func (s step) touches() []string {
	var ids []string
	if s.receiver != "" {
		ids = append(ids, s.receiver)
	}
	for _, j := range s.joins {
		ids = append(ids, j.receiver)
	}
	return append(ids, s.leaves...)
}

// named lists the zones that a step names.
func (s step) named() []string {
	var ids []string
	for _, j := range append([]join{{receiver: s.receiver, zones: s.zones}}, s.joins...) {
		for _, key := range j.zones {
			ids = append(ids, store.ZoneID(j.receiver, key))
		}
	}
	return ids
}

// apply predicts what a step does. Where nobody knows how real receivers behave, it assumes what is
// harder on yamusi, like the simulator does.
func (w *world) apply(s step) {
	r := w.receiver(s.receiver)
	switch s.kind {
	case stepPower:
		for _, key := range s.zones {
			w.setPower(r, key, s.on)
		}
	case stepInput:
		for _, key := range s.zones {
			r.setInput(key, s.input)
		}
	case stepParty:
		r.setParty(s.on, !s.theirs)
	case stepStop:
		r.quiet, r.cut = true, true
	case stepUnlink:
		w.unlink(r, s)
	case stepLink:
		w.join(r, s)
	}
	for _, r := range w.receivers {
		r.cut = r.cut || !w.heard(r)
	}
}

// heard reports whether a zone of the receiver itself plays the network player. Receivers stop it
// otherwise.
func (w *world) heard(r *receiver) bool {
	return slices.ContainsFunc(r.zones, func(z zone) bool {
		return w.source(r, &z) == source{r.id, r.player}
	})
}

func (w *world) setPower(r *receiver, key string, on bool) {
	r.zone(key).on = on
	if !on && r.link.role == yxc.RoleServer && r.link.zone == key {
		r.link = link{}
	}
}

func (r *receiver) setInput(key, input string) {
	r.zone(key).input = input
	if !r.isNetwork(input) {
		return
	}
	// There is one network player, so all zones that use it change.
	for i := range r.zones {
		if r.isNetwork(r.zones[i].input) {
			r.zones[i].input = input
		}
	}
	if r.player != input {
		r.player, r.quiet, r.cut = input, true, true
	}
}

func (r *receiver) setParty(on, ours bool) {
	r.party = on
	r.partyIsOurs = on && ours
	for i := range r.zones {
		if z := &r.zones[i]; z.key != yxc.ZoneMain && z.party && isMusicZone(z.features) {
			z.on = on
		}
	}
}

func (w *world) unlink(leader *receiver, s step) {
	for _, id := range s.leaves {
		if r := w.receiver(id); r.link.role == yxc.RoleClient {
			r.link = link{}
		}
	}
	if leader == nil {
		return
	}
	if s.end {
		leader.link = link{}
		return
	}
	leader.link.clients = slices.DeleteFunc(leader.link.clients, func(ip string) bool {
		return slices.Contains(s.strangers, ip) ||
			slices.ContainsFunc(s.leaves, func(id string) bool { return w.receiver(id).ip == ip })
	})
}

func (w *world) join(leader *receiver, s step) {
	if leader.link.role != yxc.RoleServer {
		leader.link = link{role: yxc.RoleServer, group: "new " + leader.id, zone: s.zones[0]}
	}
	for _, j := range s.joins {
		r := w.receiver(j.receiver)
		r.link = link{role: yxc.RoleClient, group: leader.link.group}
		if !slices.Contains(leader.link.clients, r.ip) {
			leader.link.clients = append(leader.link.clients, r.ip)
		}
		for _, key := range j.zones {
			r.setInput(key, yxc.InputMCLink)
		}
	}
}

func zoneID(r *receiver, key string) string { return store.ZoneID(r.id, key) }
