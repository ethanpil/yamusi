package sim

import (
	"slices"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// broadcasts are the frequencies in kHz with a station.
var broadcasts = map[string][]int{
	yxc.BandAM: {710, 1010, 1500},
	yxc.BandFM: {88_500, 93_900, 101_100, 106_700},
}

// rds is what some FM stations say about themselves.
var rds = map[int]answer{
	93_900:  {"program_type": "Pop", "program_service": "HARBOR  ", "radio_text_a": "Harbor FM, your morning show", "radio_text_b": ""},
	101_100: {"program_type": "Jazz", "program_service": "JAZZ 101", "radio_text_a": "", "radio_text_b": "Late Night Quartet"},
}

type tunerPreset struct {
	band string
	kHz  int
}

// tuner is the radio that all zones share.
type tuner struct {
	band    string
	kHz     map[string]int
	presets []tunerPreset
}

func newTuner(f *yxc.Features) tuner {
	t := tuner{
		band:    yxc.BandFM,
		kHz:     map[string]int{},
		presets: make([]tunerPreset, f.Tuner.Preset.Count),
	}
	for _, band := range f.Tuner.Funcs {
		t.kHz[band] = broadcasts[band][0]
	}
	t.presets[0] = tunerPreset{yxc.BandFM, broadcasts[yxc.BandFM][1]}
	t.presets[1] = tunerPreset{yxc.BandFM, broadcasts[yxc.BandFM][2]}
	t.presets[2] = tunerPreset{yxc.BandAM, broadcasts[yxc.BandAM][1]}
	return t
}

// preset returns the number of the current station of a band, or 0.
func (t *tuner) preset(band string) int {
	return slices.Index(t.presets, tunerPreset{band, t.kHz[band]}) + 1
}

func (r *Receiver) getTunerPresets(args arguments) (answer, yxc.Code) {
	if args.Get("band") != r.features.Tuner.Preset.Type {
		return nil, yxc.CodeInvalidParameter
	}
	list := make([]answer, len(r.tuner.presets))
	for i, preset := range r.tuner.presets {
		list[i] = answer{"band": preset.band, "number": preset.kHz, "hd_program": 0, "text": ""}
		if preset.band == "" {
			list[i]["band"] = "unknown"
		}
	}
	return answer{"preset_info": list, "func_list": []string{"clear", "move"}}, codeOK
}

func (r *Receiver) getTunerPlayInfo(arguments) (answer, yxc.Code) {
	info := answer{"band": r.tuner.band, "auto_scan": false, "auto_preset": false}
	for band, kHz := range r.tuner.kHz {
		state := answer{
			"preset": r.tuner.preset(band),
			"freq":   kHz,
			"tuned":  slices.Contains(broadcasts[band], kHz),
		}
		if band == yxc.BandFM {
			state["audio_mode"] = "stereo"
		}
		info[band] = state
	}
	info["rds"] = answer{"program_type": "", "program_service": "", "radio_text_a": "", "radio_text_b": ""}
	if said, ok := rds[r.tuner.kHz[yxc.BandFM]]; ok && r.tuner.band == yxc.BandFM {
		info["rds"] = said
	}
	return info, codeOK
}

func (r *Receiver) setTunerBand(args arguments) (answer, yxc.Code) {
	band := args.Get("band")
	if _, ok := r.tuner.kHz[band]; !ok {
		return nil, yxc.CodeInvalidParameter
	}
	r.tune(band, r.tuner.kHz[band])
	return nil, codeOK
}

func (r *Receiver) tune(band string, kHz int) {
	r.tuner.band, r.tuner.kHz[band] = band, kHz
	r.changed("tuner", "play_info_updated", true)
}

func (r *Receiver) setTunerFrequency(args arguments) (answer, yxc.Code) {
	band := args.Get("band")
	limits, ok := r.features.Tuner.Range(band)
	if !ok {
		return nil, yxc.CodeInvalidParameter
	}
	low, high, step := int(limits.Min), int(limits.Max), int(limits.Step)
	kHz := r.tuner.kHz[band]
	switch args.Get("tuning") {
	case "direct":
		num, ok := args.number("num")
		if !ok || num < low || num > high || (num-low)%step != 0 {
			return nil, yxc.CodeInvalidParameter
		}
		kHz = num
	case yxc.TuneUp:
		if kHz += step; kHz > high {
			kHz = low
		}
	case yxc.TuneDown:
		if kHz -= step; kHz < low {
			kHz = high
		}
	case yxc.TuneSearchUp:
		kHz = search(broadcasts[band], kHz, true)
	case yxc.TuneSearchDown:
		kHz = search(broadcasts[band], kHz, false)
	case yxc.TuneCancel:
	default:
		return nil, yxc.CodeInvalidParameter
	}
	r.tune(band, kHz)
	return nil, codeOK
}

// search returns the next station in a direction, and goes on at the other end of the band.
func search(stations []int, from int, up bool) int {
	if up {
		for _, kHz := range stations {
			if kHz > from {
				return kHz
			}
		}
		return stations[0]
	}
	for _, kHz := range slices.Backward(stations) {
		if kHz < from {
			return kHz
		}
	}
	return stations[len(stations)-1]
}

func (r *Receiver) recallTunerPreset(args arguments) (answer, yxc.Code) {
	z := r.zone(args.Get("zone"))
	num, ok := args.number("num")
	if z == nil || args.Get("band") != r.features.Tuner.Preset.Type || !ok || num < 1 || num > len(r.tuner.presets) {
		return nil, yxc.CodeInvalidParameter
	}
	preset := r.tuner.presets[num-1]
	if !z.features.HasInput(yxc.InputTuner) || preset.band == "" {
		return nil, yxc.CodeInvalidParameter
	}
	if !z.on || r.inParty(z) {
		return nil, yxc.CodeGuarded
	}
	r.selectInput(z, yxc.InputTuner, true)
	r.tune(preset.band, preset.kHz)
	return nil, codeOK
}

func (r *Receiver) switchTunerPreset(args arguments) (answer, yxc.Code) {
	step := map[string]int{"next": 1, "previous": -1}[args.Get("dir")]
	if step == 0 {
		return nil, yxc.CodeInvalidParameter
	}
	listening := slices.ContainsFunc(r.zones, func(z *zone) bool { return r.source(z) == yxc.InputTuner })
	if !listening {
		return nil, yxc.CodeGuarded
	}
	count := len(r.tuner.presets)
	at := r.tuner.preset(r.tuner.band) - 1
	if at < 0 && step < 0 {
		at = 0
	}
	for range count {
		at = (at + step + count) % count
		if preset := r.tuner.presets[at]; preset.band != "" {
			r.tune(preset.band, preset.kHz)
			return nil, codeOK
		}
	}
	return nil, yxc.CodeGuarded
}

func (r *Receiver) storeTunerPreset(args arguments) (answer, yxc.Code) {
	num, ok := args.number("num")
	if !ok || num < 1 || num > len(r.tuner.presets) {
		return nil, yxc.CodeInvalidParameter
	}
	r.tuner.presets[num-1] = tunerPreset{r.tuner.band, r.tuner.kHz[r.tuner.band]}
	r.changed("tuner", "preset_info_updated", true)
	return nil, codeOK
}
