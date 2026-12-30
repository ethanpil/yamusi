package sim

import (
	"slices"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// soundSetting is an endpoint that changes one value of getStatus.
type soundSetting struct {
	// needs is the function that the zone must have. Its range has the same ID.
	needs string
	// field is the name in getStatus.
	field string
	// parameter is the name in the request.
	parameter string
	// choices returns the allowed texts. Settings without it are numbers or switches.
	choices func(*yxc.ZoneFeatures) []string
	number  bool
}

func onOff(function string) soundSetting {
	return soundSetting{needs: function, field: function, parameter: "enable"}
}

func amount(function, parameter string) soundSetting {
	return soundSetting{needs: function, field: function, parameter: parameter, number: true}
}

func choice(function, parameter string, choices func(*yxc.ZoneFeatures) []string) soundSetting {
	return soundSetting{needs: function, field: function, parameter: parameter, choices: choices}
}

const toneEndpoint = "setToneControl"

// soundSettings holds the endpoints by their names. Tone control is special, because it has three
// parameters.
var soundSettings = map[string]soundSetting{
	"setSurroundAI":      onOff(yxc.FuncSurroundAI),
	"setDirect":          onOff(yxc.FuncDirect),
	"setPureDirect":      onOff(yxc.FuncPureDirect),
	"setEnhancer":        onOff(yxc.FuncEnhancer),
	"setExtraBass":       onOff(yxc.FuncExtraBass),
	"setAdaptiveDrc":     onOff(yxc.FuncAdaptiveDRC),
	"setMono":            onOff(yxc.FuncMono),
	"setBalance":         amount(yxc.FuncBalance, "value"),
	"setDialogueLevel":   amount(yxc.FuncDialogueLevel, "value"),
	"setDialogueLift":    amount(yxc.FuncDialogueLift, "value"),
	"setSubwooferVolume": amount(yxc.FuncSubwooferVolume, "volume"),
	"setSoundProgram": choice(yxc.FuncSoundProgram, "program",
		func(f *yxc.ZoneFeatures) []string { return f.SoundPrograms }),
	"setSurroundDecoderType": choice(yxc.FuncSurroundDecoder, "type",
		func(f *yxc.ZoneFeatures) []string { return f.SurroundDecoderTypes }),
	"setLinkControl": choice(yxc.FuncLinkControl, "control",
		func(f *yxc.ZoneFeatures) []string { return f.LinkControls }),
	"setLinkAudioDelay": choice(yxc.FuncLinkAudioDelay, "delay",
		func(f *yxc.ZoneFeatures) []string { return f.LinkAudioDelays }),
	toneEndpoint: {needs: yxc.FuncToneControl, field: yxc.FuncToneControl},
}

func defaultSettings(f *yxc.ZoneFeatures) map[string]any {
	settings := map[string]any{}
	for endpoint, s := range soundSettings {
		switch {
		case !f.HasFunc(s.needs):
		case endpoint == toneEndpoint:
			settings[s.field] = answer{"mode": f.ToneControlModes[0], "bass": 0, "treble": 0}
		case s.choices != nil:
			values := s.choices(f)
			settings[s.field] = values[len(values)-1]
		case s.number:
			settings[s.field] = 0
		default:
			settings[s.field] = false
		}
	}
	return settings
}

func (s soundSetting) change(r *Receiver, z *zone, args arguments) yxc.Code {
	value, ok := s.parse(z, args)
	if !ok {
		return yxc.CodeInvalidParameter
	}
	z.settings[s.field] = value
	r.changed(z.id, "status_updated", true)
	return codeOK
}

func (s soundSetting) parse(z *zone, args arguments) (any, bool) {
	switch {
	case s.field == yxc.FuncToneControl:
		return parseTone(z, args)
	case s.choices != nil:
		values := s.choices(z.features)
		value := args.Get(s.parameter)
		if value == "toggle" && slices.Contains(values, value) {
			value = nextChoice(values, z.settings[s.field].(string))
		}
		return value, slices.Contains(values, value)
	case s.number:
		return z.inRange(s.needs, args, s.parameter)
	default:
		return args.flag(s.parameter)
	}
}

// nextChoice skips the first entry, which is "toggle" itself.
func nextChoice(values []string, current string) string {
	next := slices.Index(values, current) + 1
	if next >= len(values) {
		next = 1
	}
	return values[next]
}

func (z *zone) inRange(id string, args arguments, parameter string) (any, bool) {
	n, ok := args.number(parameter)
	limits, known := z.features.Range(id)
	return n, ok && known && n >= int(limits.Min) && n <= int(limits.Max)
}

func parseTone(z *zone, args arguments) (any, bool) {
	old := z.settings[yxc.FuncToneControl].(answer)
	tone := answer{"mode": old["mode"], "bass": old["bass"], "treble": old["treble"]}
	if mode := args.Get("mode"); mode != "" {
		if !slices.Contains(z.features.ToneControlModes, mode) {
			return nil, false
		}
		tone["mode"] = mode
	}
	for _, name := range []string{"bass", "treble"} {
		if !args.Has(name) {
			continue
		}
		value, ok := z.inRange(yxc.FuncToneControl, args, name)
		if !ok {
			return nil, false
		}
		tone[name] = value
	}
	return tone, true
}
