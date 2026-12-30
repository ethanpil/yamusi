package sim

import (
	"encoding/json/v2"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

type subscriber struct {
	port    uint16
	expires time.Time
}

type packet struct {
	data []byte
	to   []netip.AddrPort
}

// subscribe registers a client that asks for events. There is one subscription per address, so two
// programs on one host steal it from each other, like with real receivers.
func (r *Receiver) subscribe(req *http.Request) {
	port, err := strconv.ParseUint(req.Header.Get("X-AppPort"), 10, 16)
	if err != nil || port == 0 || !strings.HasPrefix(req.Header.Get("X-AppName"), "MusicCast/") {
		return
	}
	from, err := netip.ParseAddrPort(req.RemoteAddr)
	if err != nil {
		return
	}
	r.subscribers[from.Addr()] = subscriber{
		port:    uint16(port),
		expires: time.Now().Add(r.options.EventExpiry),
	}
}

// changed notes something for the next event: a new value, or a flag that asks to fetch it.
func (r *Receiver) changed(section, field string, value any) {
	if r.pending[section] == nil {
		r.pending[section] = map[string]any{}
	}
	r.pending[section][field] = value
}

// announce hands the noted changes to the sender as one event.
func (r *Receiver) announce() {
	if len(r.pending) == 0 {
		return
	}
	event := map[string]any{"device_id": strings.ToUpper(r.deviceID)}
	for section, fields := range r.pending {
		event[section] = fields
	}
	r.pending = map[string]map[string]any{}
	if r.offline || r.quirks.DropEvents {
		return
	}
	to := r.currentSubscribers()
	if len(to) == 0 {
		return
	}
	data, err := json.Marshal(event, json.Deterministic(true))
	if err != nil {
		return
	}
	select {
	case r.outbox <- packet{data: data, to: to}:
	default:
		// UDP loses packets when it can't keep up. So does this.
	}
}

func (r *Receiver) currentSubscribers() []netip.AddrPort {
	var to []netip.AddrPort
	for addr, s := range r.subscribers {
		if time.Now().After(s.expires) {
			delete(r.subscribers, addr)
			continue
		}
		to = append(to, netip.AddrPortFrom(addr, s.port))
	}
	return to
}

func (r *Receiver) sendEvents() {
	for {
		select {
		case <-r.ctx.Done():
			return
		case p := <-r.outbox:
			for _, to := range p.to {
				_, _ = r.udp.WriteToUDPAddrPort(p.data, to)
			}
		}
	}
}

// reportPlayTime announces the position every second, like real receivers.
func (r *Receiver) reportPlayTime() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			r.do(func() {
				if r.player.status == playing {
					r.changed("netusb", "play_time", int(r.position().Seconds()))
				}
			})
		}
	}
}
