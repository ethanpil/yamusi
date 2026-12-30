package sim

import (
	"fmt"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// The functions in this file do what people do without the controller under test: with the remote
// control, the knobs, or another app. They don't show up in Calls. Clients learn of them through events
// and polling.

// inZone runs f on a zone. An unknown zone is a mistake in the test or program that uses this package.
func (r *Receiver) inZone(id string, f func(*zone)) {
	r.do(func() {
		z := r.zone(id)
		if z == nil {
			panic(fmt.Sprintf("sim: %s has no zone %q", r.options.Fixture, id))
		}
		f(z)
	})
}

// SetPowerByRemote turns a zone on or off, without PowerOnDelay.
func (r *Receiver) SetPowerByRemote(zoneID string, on bool) {
	r.inZone(zoneID, func(z *zone) {
		if on {
			r.powerOn(z)
		} else {
			r.powerOff(z)
		}
	})
}

// SetInputByRemote selects an input, which also turns the zone on.
func (r *Receiver) SetInputByRemote(zoneID, input string) {
	r.inZone(zoneID, func(z *zone) {
		if !z.features.HasInput(input) {
			panic(fmt.Sprintf("sim: %s has no input %q in %s", r.options.Fixture, input, zoneID))
		}
		r.powerOn(z)
		r.selectInput(z, input, true)
	})
}

// SetVolumeByRemote sets the raw volume, up to the maximum of the zone.
func (r *Receiver) SetVolumeByRemote(zoneID string, volume int) {
	r.inZone(zoneID, func(z *zone) { r.changeVolume(z, volume) })
}

// SetMuteByRemote mutes a zone or ends that.
func (r *Receiver) SetMuteByRemote(zoneID string, on bool) {
	r.inZone(zoneID, func(z *zone) { r.changeMute(z, on) })
}

// SetMaxVolume changes the "Max Volume" setting in the receiver's own menu.
func (r *Receiver) SetMaxVolume(zoneID string, volume int) {
	r.inZone(zoneID, func(z *zone) {
		z.maxVolume = volume
		r.changeVolume(z, z.volume)
		r.changed(z.id, "status_updated", true)
	})
}

// SetFixedVolume changes the "Volume" setting in the receiver's own menu to fixed or variable. A fixed
// volume refuses changes and shows up in the disable flags.
func (r *Receiver) SetFixedVolume(zoneID string, fixed bool) {
	r.inZone(zoneID, func(z *zone) {
		z.fixed = fixed
		r.changed(z.id, "status_updated", true)
	})
}

// SetSoundByRemote changes a sound setting by its name in getStatus, without checking the value.
func (r *Receiver) SetSoundByRemote(zoneID, setting string, value any) {
	r.inZone(zoneID, func(z *zone) {
		if _, ok := z.settings[setting]; !ok {
			panic(fmt.Sprintf("sim: %s has no %s in %s", r.options.Fixture, setting, zoneID))
		}
		z.settings[setting] = value
		r.changed(z.id, "status_updated", true)
	})
}

// TuneByRemote changes the station of the tuner.
func (r *Receiver) TuneByRemote(band string, kHz int) {
	r.do(func() { r.tune(band, kHz) })
}

// PlayByOtherApp starts music that somebody sends from another app, such as Spotify or AirPlay. It turns
// the zone on and takes over the network player.
func (r *Receiver) PlayByOtherApp(zoneID, input, title string, length time.Duration) {
	r.inZone(zoneID, func(z *zone) {
		if !r.features.IsNetUSB(input) || !z.features.HasInput(input) {
			panic(fmt.Sprintf("sim: no app can play to %q in %s", input, zoneID))
		}
		r.powerOn(z)
		r.selectInput(z, input, false)
		it := track(input, title, 0)
		it.duration = length
		r.playProgram(programOf(it))
	})
}

// PressByRemote presses a playback key, such as yxc.PlaybackPause. It does nothing if the key doesn't work
// right now.
func (r *Receiver) PressByRemote(command string) {
	r.do(func() {
		r.setPlayback(arguments{Values: map[string][]string{"playback": {command}}})
	})
}

// SetPartyModeByRemote presses the party key if party mode is in the other state.
func (r *Receiver) SetPartyModeByRemote(on bool) {
	r.do(func() {
		if on != r.party && r.features.HasFunc(yxc.FuncPartyMode) {
			r.changeParty(on)
		}
	})
}
