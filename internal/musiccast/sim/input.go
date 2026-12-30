package sim

import (
	"fmt"
	"slices"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

func (r *Receiver) setInput(z *zone, args arguments) yxc.Code {
	input, mode := args.Get("input"), args.Get("mode")
	if !z.features.HasInput(input) || (mode != "" && mode != yxc.ModeNoAutoplay) {
		return yxc.CodeInvalidParameter
	}
	if r.inParty(z) {
		// The zone plays what Main plays. That it refuses anything else is a guess.
		return yxc.CodeGuarded
	}
	r.selectInput(z, input, mode == "")
	return codeOK
}

// selectInput changes the input of a zone. If it is a network input, all other zones on a different
// network input change, too, because there is only one network player.
func (r *Receiver) selectInput(z *zone, input string, autoplay bool) {
	isNew := z.input != input
	r.moveInput(z, input)
	if !r.features.IsNetUSB(input) {
		r.stopIfUnheard()
		return
	}
	for _, other := range r.zones {
		if r.features.IsNetUSB(other.input) {
			r.moveInput(other, input)
		}
	}
	if r.player.input != input {
		r.stopPlayer()
		r.player.input = input
		r.playInfoChanged()
	}
	last := r.player.last[input]
	if autoplay && isNew && last != nil && r.player.status == stopped {
		r.playProgram(last)
	}
}

func (r *Receiver) moveInput(z *zone, input string) {
	if z.input == input {
		return
	}
	z.input = input
	r.changed(z.id, "input", input)
	// By Yamaha's documents, groups don't notice new inputs. The clients of a leader then hear its new
	// input. A client that selects something else stays listed until the controller removes it.
	if r.quirks.UnlinkOnInputChange && r.link.started && r.link.zone == z.id {
		r.disband()
	}
}

// inParty reports whether a zone plays what Main plays because of party mode. Zone 4 can do that only
// with HDMI.
func (r *Receiver) inParty(z *zone) bool {
	return r.party && z.id != yxc.ZoneMain && (z.id != yxc.Zone4 || isHDMI(r.mainZone().input))
}

// reportedInput is the input that getStatus shows. Yamaha's manual says that in party mode, zones play
// Main's input. That they also report it is a guess.
func (r *Receiver) reportedInput(z *zone) string {
	if r.inParty(z) {
		return r.mainZone().input
	}
	return z.input
}

// source returns the input that is audible in a zone, or "" when there is none.
func (r *Receiver) source(z *zone) string {
	if !z.on {
		return ""
	}
	if r.inParty(z) || z.input == yxc.InputMainSync {
		return r.source(r.mainZone())
	}
	return z.input
}

// hears describes the sound in a zone: the address of pushed media, the title of other network music,
// or the input. It is "" in silence.
func (r *Receiver) hears(z *zone) string {
	switch source := r.source(z); {
	case source == "":
		return ""
	case source == yxc.InputMCLink:
		if leader := r.link.leader; leader != nil && leader.sends() {
			return leader.hears(leader.zone(leader.link.zone))
		}
		return ""
	case r.features.IsNetUSB(source):
		if r.player.input != source || r.player.status != playing {
			return ""
		}
		return r.player.item.label()
	default:
		return "input:" + source
	}
}

// station returns what a zone hears from a tuner, which can be the one of the leader.
func (r *Receiver) station(z *zone) string {
	switch {
	case r.hears(z) != "input:"+yxc.InputTuner:
		return ""
	case r.source(z) == yxc.InputMCLink:
		return r.link.leader.station(r.link.leader.zone(r.link.leader.link.zone))
	default:
		return fmt.Sprintf("%s %d", r.tuner.band, r.tuner.kHz[r.tuner.band])
	}
}

// stopIfUnheard ends network music when the last zone that played it is off or on another input.
func (r *Receiver) stopIfUnheard() {
	if r.player.status == stopped {
		return
	}
	for _, z := range r.zones {
		if r.source(z) == r.player.input {
			return
		}
	}
	r.stopPlayer()
}

func (r *Receiver) setPartyMode(args arguments) (answer, yxc.Code) {
	on, ok := args.flag("enable")
	switch {
	case !r.features.HasFunc(yxc.FuncPartyMode):
		return nil, yxc.CodeInvalidRequest
	case !ok:
		return nil, yxc.CodeInvalidParameter
	case on && !r.mainZone().on:
		return nil, yxc.CodeGuarded
	case on != r.party:
		r.changeParty(on)
	}
	return nil, codeOK
}

// changeParty also turns the other zones on and off, as aiomusiccast found. Zone 4 is left out, because it
// takes part only with HDMI. That zones turn off even if they were on before is a guess.
func (r *Receiver) changeParty(on bool) {
	r.party = on
	r.changed("system", "func_status_updated", true)
	for _, z := range r.zones {
		if z.id != yxc.ZoneMain {
			r.changed(z.id, "input", r.reportedInput(z))
		}
		switch {
		case z.id == yxc.ZoneMain || z.id == yxc.Zone4:
		case on:
			r.wake(z)
		default:
			r.powerOff(z)
		}
	}
	r.stopIfUnheard()
}

// setPartyVolume and setPartyMute follow yxc, which had to guess them.
func (r *Receiver) setPartyVolume(args arguments) (answer, yxc.Code) {
	step := map[string]int{"up": 1, "down": -1}[args.Get("volume")]
	switch {
	case !r.features.HasFunc(yxc.FuncPartyVolume):
		return nil, yxc.CodeInvalidRequest
	case step == 0:
		return nil, yxc.CodeInvalidParameter
	case !r.party:
		return nil, yxc.CodeGuarded
	}
	for _, z := range r.partyZones() {
		r.changeVolume(z, z.volume+step)
	}
	return nil, codeOK
}

func (r *Receiver) setPartyMute(args arguments) (answer, yxc.Code) {
	on, ok := args.flag("enable")
	switch {
	case !r.features.HasFunc(yxc.FuncPartyMute):
		return nil, yxc.CodeInvalidRequest
	case !ok:
		return nil, yxc.CodeInvalidParameter
	case !r.party:
		return nil, yxc.CodeGuarded
	}
	r.partyMute = on
	r.changed("system", "func_status_updated", true)
	for _, z := range r.partyZones() {
		r.changeMute(z, on)
	}
	return nil, codeOK
}

func (r *Receiver) partyZones() []*zone {
	return slices.DeleteFunc(slices.Clone(r.zones), func(z *zone) bool {
		return !z.on || !z.features.HasFunc(yxc.FuncVolume)
	})
}
