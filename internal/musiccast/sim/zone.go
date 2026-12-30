package sim

import (
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// defaultVolume is a quiet raw volume, about -50 dB.
const defaultVolume = 60

type zone struct {
	id        string
	features  *yxc.ZoneFeatures
	on        bool
	input     string
	volume    int
	maxVolume int
	mute      bool
	// fixed means that the volume is set to "fixed" in the receiver's menu.
	fixed bool
	// settings holds the sound settings by their name in getStatus.
	settings     map[string]any
	sleepMinutes int
	sleep        alarm
	waking       alarm
	scenes       []string
}

func newZone(features *yxc.Features, f *yxc.ZoneFeatures) *zone {
	z := &zone{id: f.ID, features: f, settings: defaultSettings(f)}
	if volume, ok := f.Range(yxc.FuncVolume); ok {
		z.volume, z.maxVolume = defaultVolume, int(volume.Max)
	}
	local := slices.DeleteFunc(slices.Clone(f.Inputs), func(id string) bool {
		return features.IsNetUSB(id) || id == yxc.InputMainSync || id == yxc.InputTuner
	})
	z.input = local[0]
	for i := range f.Scenes {
		z.scenes = append(z.scenes, local[i%len(local)])
	}
	return z
}

func (r *Receiver) zone(id string) *zone {
	for _, z := range r.zones {
		if z.id == id {
			return z
		}
	}
	return nil
}

func (r *Receiver) mainZone() *zone { return r.zone(yxc.ZoneMain) }

// zoneAction is an endpoint of a zone.
type zoneAction struct {
	// needs is the function that the zone must have.
	needs string
	// inStandby is true when it works while the zone is off. That the others are refused then is a
	// guess, which forces a controller to do things in the documented order.
	inStandby bool
	run       func(*Receiver, *zone, arguments) yxc.Code
}

var zoneActions = map[string]zoneAction{
	"setPower":           {needs: yxc.FuncPower, inStandby: true, run: (*Receiver).setPower},
	"setSleep":           {needs: yxc.FuncSleep, run: (*Receiver).setSleep},
	"setVolume":          {needs: yxc.FuncVolume, run: (*Receiver).setVolume},
	"setMute":            {needs: yxc.FuncMute, run: (*Receiver).setMute},
	"setInput":           {run: (*Receiver).setInput},
	"prepareInputChange": {needs: yxc.FuncPrepareInputChange, inStandby: true, run: prepareInputChange},
	"recallScene":        {needs: yxc.FuncScene, inStandby: true, run: (*Receiver).recallScene},
	"controlCursor":      {needs: yxc.FuncCursor, run: controlCursor},
	"controlMenu":        {needs: yxc.FuncMenu, run: controlMenu},
}

func (r *Receiver) controlZone(z *zone, name string, args arguments) (answer, yxc.Code) {
	switch name {
	case "getStatus":
		return r.zoneStatus(z), codeOK
	case "getSignalInfo":
		if !z.features.HasFunc(yxc.FuncSignalInfo) {
			return nil, yxc.CodeInvalidRequest
		}
		return r.signalInfo(z), codeOK
	case "getSoundProgramList":
		if !z.features.HasFunc(yxc.FuncSoundProgram) {
			return nil, yxc.CodeInvalidRequest
		}
		return answer{"sound_program_list": z.features.SoundPrograms}, codeOK
	}
	if act, ok := zoneActions[name]; ok {
		return nil, act.apply(r, z, args)
	}
	if setting, ok := soundSettings[name]; ok {
		act := zoneAction{needs: setting.needs, run: setting.change}
		return nil, act.apply(r, z, args)
	}
	return nil, yxc.CodeInvalidRequest
}

func (a zoneAction) apply(r *Receiver, z *zone, args arguments) yxc.Code {
	switch {
	case a.needs != "" && !z.features.HasFunc(a.needs):
		return yxc.CodeInvalidRequest
	case !z.on && !a.inStandby:
		return yxc.CodeGuarded
	default:
		return a.run(r, z, args)
	}
}

func (r *Receiver) zoneStatus(z *zone) answer {
	input := r.reportedInput(z)
	status := answer{
		"power":               power(z.on),
		"sleep":               z.sleepMinutes,
		"input":               input,
		"input_text":          inputName(input),
		"distribution_enable": r.linkable(input),
		"disable_flags":       0,
	}
	if r.features.HasFunc(yxc.FuncPartyMode) {
		status["party_enable"] = z.id != yxc.Zone4
	}
	maps.Copy(status, z.settings)
	if z.features.HasFunc(yxc.FuncVolume) {
		status["volume"] = z.volume
		status["mute"] = z.mute
		status["max_volume"] = z.maxVolume
		status["actual_volume"] = z.actualVolume()
	}
	if z.fixed {
		status["disable_flags"] = yxc.DisabledVolume | yxc.DisabledMute
	}
	return status
}

func (z *zone) actualVolume() answer {
	display, _ := z.features.Range("actual_volume_db")
	value := math.Min(display.Min+float64(z.volume)*display.Step, display.Max)
	return answer{"mode": "db", "value": value, "unit": "dB"}
}

func power(on bool) string {
	if on {
		return yxc.PowerOn
	}
	return yxc.PowerStandby
}

func (r *Receiver) linkable(input string) bool {
	known, ok := r.features.Input(input)
	return ok && known.Linkable
}

func (r *Receiver) setPower(z *zone, args arguments) yxc.Code {
	switch args.Get("power") {
	case yxc.PowerOn:
		r.wake(z)
	case yxc.PowerStandby:
		r.powerOff(z)
	case "toggle":
		if z.on {
			r.powerOff(z)
		} else {
			r.wake(z)
		}
	default:
		return yxc.CodeInvalidParameter
	}
	return codeOK
}

// wake turns a zone on after a delay. Until then it still reports standby. Asking again doesn't make it
// take longer.
func (r *Receiver) wake(z *zone) {
	if !z.on && !z.waking.active {
		z.waking.start(r, r.options.PowerOnDelay, func() { r.powerOn(z) })
	}
}

func (r *Receiver) powerOn(z *zone) {
	z.waking.stop()
	if z.on {
		return
	}
	z.on = true
	r.changed(z.id, "power", yxc.PowerOn)
}

func (r *Receiver) powerOff(z *zone) {
	z.waking.stop()
	if !z.on {
		return
	}
	z.on = false
	r.clearSleep(z)
	r.changed(z.id, "power", yxc.PowerStandby)
	if r.link.role == yxc.RoleServer && r.link.zone == z.id {
		r.disband()
	}
	r.stopIfUnheard()
}

func (r *Receiver) setSleep(z *zone, args arguments) yxc.Code {
	minutes, ok := args.number("sleep")
	if !ok || !slices.Contains([]int{0, 30, 60, 90, 120}, minutes) {
		return yxc.CodeInvalidParameter
	}
	r.clearSleep(z)
	if minutes > 0 {
		z.sleepMinutes = minutes
		z.sleep.start(r, r.real(time.Duration(minutes)*time.Minute), func() { r.powerOff(z) })
	}
	r.changed(z.id, "status_updated", true)
	return codeOK
}

func (r *Receiver) clearSleep(z *zone) {
	z.sleep.stop()
	z.sleepMinutes = 0
}

func (r *Receiver) setVolume(z *zone, args arguments) yxc.Code {
	if z.fixed {
		return yxc.CodeGuarded
	}
	step := 1
	if args.Has("step") {
		var ok bool
		if step, ok = args.number("step"); !ok || step < 1 {
			return yxc.CodeInvalidParameter
		}
	}
	switch args.Get("volume") {
	case "up":
		r.changeVolume(z, z.volume+step)
		return codeOK
	case "down":
		r.changeVolume(z, z.volume-step)
		return codeOK
	}
	volume, ok := args.number("volume")
	limits, _ := z.features.Range(yxc.FuncVolume)
	// Whether receivers refuse more than their maximum or lower it is unknown. Refusing makes such a
	// mistake visible.
	if !ok || volume < int(limits.Min) || volume > z.maxVolume {
		return yxc.CodeInvalidParameter
	}
	r.changeVolume(z, volume)
	return codeOK
}

func (r *Receiver) changeVolume(z *zone, volume int) {
	limits, _ := z.features.Range(yxc.FuncVolume)
	volume = min(max(volume, int(limits.Min)), z.maxVolume)
	if volume != z.volume {
		z.volume = volume
		r.changed(z.id, "volume", volume)
	}
}

func (r *Receiver) setMute(z *zone, args arguments) yxc.Code {
	on, ok := args.flag("enable")
	if !ok {
		return yxc.CodeInvalidParameter
	}
	if z.fixed {
		return yxc.CodeGuarded
	}
	r.changeMute(z, on)
	return codeOK
}

func (r *Receiver) changeMute(z *zone, on bool) {
	if on != z.mute {
		z.mute = on
		r.changed(z.id, "mute", on)
	}
}

func prepareInputChange(_ *Receiver, z *zone, args arguments) yxc.Code {
	return oneOf(z.features.Inputs, args.Get("input"))
}

func controlCursor(_ *Receiver, z *zone, args arguments) yxc.Code {
	return oneOf(z.features.CursorKeys, args.Get("cursor"))
}

func controlMenu(_ *Receiver, z *zone, args arguments) yxc.Code {
	return oneOf(z.features.MenuKeys, args.Get("menu"))
}

func oneOf(allowed []string, value string) yxc.Code {
	if !slices.Contains(allowed, value) {
		return yxc.CodeInvalidParameter
	}
	return codeOK
}

// recallScene selects the input of a scene. Scenes wake the zone, unlike other requests.
func (r *Receiver) recallScene(z *zone, args arguments) yxc.Code {
	num, ok := args.number("num")
	if !ok || num < 1 || num > len(z.scenes) {
		return yxc.CodeInvalidParameter
	}
	if r.inParty(z) {
		return yxc.CodeGuarded
	}
	r.powerOn(z)
	r.selectInput(z, z.scenes[num-1], true)
	return codeOK
}

// signalInfo describes what the zone plays. Inputs with a cable report nothing.
func (r *Receiver) signalInfo(z *zone) answer {
	audio := answer{"error": 0, "format": "", "fs": ""}
	if source := r.source(z); r.features.IsNetUSB(source) && source != yxc.InputMCLink {
		if it := r.player.item; it != nil && r.player.status == playing {
			audio["format"], audio["fs"] = it.format.name, it.format.rateText()
		}
	}
	return answer{"audio": audio}
}

func isHDMI(input string) bool { return strings.HasPrefix(input, "hdmi") }
