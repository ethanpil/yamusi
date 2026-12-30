package sim

import (
	"maps"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// State is what a receiver does at one moment. It is a copy.
type State struct {
	Offline   bool
	PartyMode bool
	Zones     []ZoneState
	Player    PlayerState
	Tuner     TunerState
	Link      LinkState
	// Subscribers is how many clients get events.
	Subscribers int
	// MaxParallel is the most requests that were in progress at once. More than one means that a
	// controller doesn't wait for answers, which real receivers don't like.
	MaxParallel int
}

// ZoneState is the state of a zone.
type ZoneState struct {
	ID        string
	On        bool
	Input     string
	Volume    int
	MaxVolume int
	Mute      bool
	// Sleep is the setting of the sleep timer in minutes.
	Sleep int
	// Settings holds the sound settings by their name in getStatus.
	Settings map[string]any
	// Hears says what is audible, apart from volume and mute: the address of pushed media, the title of
	// other network music, "input:" and an input such as hdmi1, or "" in silence. It looks through links,
	// party mode, and main_sync.
	Hears string
	// Station is what the tuner receives that the zone hears, such as "fm 93900", or "".
	Station string
	// Waking says that it reports standby, but turns on soon. See PowerOnDelay.
	Waking bool
}

// PlayerState is the state of the network player.
type PlayerState struct {
	Input string
	// Playback is "stop", "loading", "play", or "pause".
	Playback string
	// URL is the address of pushed media. It is empty for other music.
	URL       string
	Title     string
	Position  time.Duration
	Duration  time.Duration
	NextURL   string
	Transport string
}

// TunerState is the state of the tuner.
type TunerState struct {
	Band string
	KHz  int
}

// LinkState is how a receiver is linked.
type LinkState struct {
	Role yxc.Role
	// Group is "" outside of a group.
	Group string
	// Working is true when a leader sends music or a client gets it.
	Working bool
	// Zones are the leader's zone or the client's zones that are on mc_link.
	Zones []string
	// Clients holds the addresses that a leader sends to.
	Clients []string
}

// Zone returns the state of one zone, or an empty state if there is no such zone.
func (s State) Zone(id string) ZoneState {
	for _, z := range s.Zones {
		if z.ID == id {
			return z
		}
	}
	return ZoneState{}
}

// State returns what the receiver does now.
func (r *Receiver) State() State {
	var s State
	r.do(func() {
		s = State{
			Offline: r.offline, PartyMode: r.party,
			Player:      r.playerState(),
			Tuner:       TunerState{Band: r.tuner.band, KHz: r.tuner.kHz[r.tuner.band]},
			Link:        r.linkState(),
			Subscribers: len(r.currentSubscribers()),
			MaxParallel: r.maxParallel,
		}
		for _, z := range r.zones {
			s.Zones = append(s.Zones, ZoneState{
				ID: z.id, On: z.on, Input: r.reportedInput(z), Volume: z.volume, MaxVolume: z.maxVolume,
				Mute: z.mute, Sleep: z.sleepMinutes, Settings: maps.Clone(z.settings), Hears: r.hears(z), Station: r.station(z), Waking: z.waking.active,
			})
		}
	})
	return s
}

var playbackNames = map[playStatus]string{stopped: "stop", loading: "loading", playing: "play", paused: "pause"}

func (r *Receiver) playerState() PlayerState {
	p := PlayerState{
		Input: r.player.input, Playback: playbackNames[r.player.status], Position: r.position(),
		Transport: r.transportState(),
	}
	if it := r.player.item; it != nil {
		p.Title, p.Duration, p.URL = it.title, it.duration, it.uri
	}
	if r.transport.next != nil {
		p.NextURL = r.transport.next.uri
	}
	return p
}

func (r *Receiver) linkState() LinkState {
	switch r.link.role {
	case yxc.RoleServer:
		return LinkState{
			Role: r.link.role, Group: r.link.group, Working: r.link.status == yxc.LinkWorking,
			Zones: []string{r.link.zone}, Clients: slices.Clone(r.link.clients),
		}
	case yxc.RoleClient:
		return LinkState{
			Role: r.link.role, Group: r.link.group, Working: r.link.leader != nil,
			Zones: r.zonesOnLink(),
		}
	default:
		return LinkState{Role: yxc.RoleNone}
	}
}

// Calls returns the requests to the receiver so far, oldest first. It keeps at least the last 5,000.
func (r *Receiver) Calls() []Call {
	var calls []Call
	r.do(func() { calls = slices.Clone(r.calls) })
	return calls
}

// CallsTo returns the requests to one endpoint, such as "main/setInput" or "AVTransport/Play".
func (r *Receiver) CallsTo(endpoint string) []Call {
	return slices.DeleteFunc(r.Calls(), func(c Call) bool { return c.Endpoint != endpoint })
}

// ForgetCalls empties the lists of requests in both directions.
func (r *Receiver) ForgetCalls() {
	r.do(func() { r.calls, r.media, r.maxParallel = nil, nil, 0 })
}

// MediaRequests returns the requests for media so far, oldest first. It keeps at least the last 5,000.
func (r *Receiver) MediaRequests() []MediaRequest {
	var requests []MediaRequest
	r.do(func() {
		for _, request := range r.media {
			requests = append(requests, *request)
		}
	})
	return requests
}
