package house

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// soundControl is a sound setting that yamusi knows. A zone has it if its capability report and its status do.
type soundControl struct {
	id, name string
	// function is the name in the zone's func_list, and of its range.
	function string
	// options is set for choices, and number is true for sliders. The others are switches.
	options func(*yxc.ZoneFeatures) []string
	number  bool
	// get returns nil if the receiver doesn't report it.
	get  func(*yxc.ZoneStatus) any
	set  func(z *yxc.ZoneStatus, value any)
	send func(ctx context.Context, c *yxc.Client, zone string, value any) error
	// off reports whether it has no effect now. It may be nil.
	off func(*yxc.ZoneFeatures, *yxc.ZoneStatus) bool
}

func soundSwitch(function, name string, field func(*yxc.ZoneStatus) **bool, send func(*yxc.Client, context.Context, string, bool) error) soundControl {
	return soundControl{
		id: function, name: name, function: function, get: pointed(field), set: point(field),
		send: func(ctx context.Context, c *yxc.Client, zone string, value any) error {
			return send(c, ctx, zone, value.(bool))
		},
	}
}

func soundSlider(function, name string, field func(*yxc.ZoneStatus) **int, send func(*yxc.Client, context.Context, string, int) error) soundControl {
	return soundControl{
		id: function, name: name, function: function, number: true, get: pointed(field), set: point(field),
		send: func(ctx context.Context, c *yxc.Client, zone string, value any) error {
			return send(c, ctx, zone, value.(int))
		},
	}
}

func soundChoice(function, name string, options func(*yxc.ZoneFeatures) []string, field func(*yxc.ZoneStatus) *string,
	send func(*yxc.Client, context.Context, string, string) error,
) soundControl {
	return soundControl{
		id: function, name: name, function: function, options: options,
		get: func(z *yxc.ZoneStatus) any {
			if *field(z) == "" {
				return nil
			}
			return *field(z)
		},
		set: func(z *yxc.ZoneStatus, value any) { *field(z) = value.(string) },
		send: func(ctx context.Context, c *yxc.Client, zone string, value any) error {
			return send(c, ctx, zone, value.(string))
		},
	}
}

func pointed[T any](field func(*yxc.ZoneStatus) **T) func(*yxc.ZoneStatus) any {
	return func(z *yxc.ZoneStatus) any {
		if value := *field(z); value != nil {
			return *value
		}
		return nil
	}
}

func point[T any](field func(*yxc.ZoneStatus) **T) func(*yxc.ZoneStatus, any) {
	return func(z *yxc.ZoneStatus, value any) { *field(z) = new(value.(T)) }
}

const (
	toneManual       = "manual"
	surroundDecoding = "surr_decoder"
)

// tone is a control for one part of the tone control. value reads that part, and change sets it.
func tone(id, name string, number bool, value func(*yxc.ToneControl) any, change func(*yxc.ToneControl, any)) soundControl {
	control := soundControl{
		id: id, name: name, function: yxc.FuncToneControl, number: number,
		get: func(z *yxc.ZoneStatus) any {
			if z.ToneControl == nil {
				return nil
			}
			t := z.ToneControl
			return value(&yxc.ToneControl{Mode: t.Mode, Bass: &t.Bass, Treble: &t.Treble})
		},
		set: func(z *yxc.ZoneStatus, value any) {
			next := *z.ToneControl // Others may read the old one.
			changed := yxc.ToneControl{Mode: next.Mode, Bass: &next.Bass, Treble: &next.Treble}
			change(&changed, value)
			next.Mode, next.Bass, next.Treble = changed.Mode, *changed.Bass, *changed.Treble
			z.ToneControl = &next
		},
		send: func(ctx context.Context, c *yxc.Client, zone string, value any) error {
			var t yxc.ToneControl
			change(&t, value)
			return c.SetToneControl(ctx, zone, t)
		},
	}
	if number {
		control.off = func(f *yxc.ZoneFeatures, z *yxc.ZoneStatus) bool {
			mode := z.ToneControl.Mode
			return slices.Contains(f.ToneControlModes, toneManual) && mode != "" && mode != toneManual
		}
	} else {
		control.options = func(f *yxc.ZoneFeatures) []string { return f.ToneControlModes }
	}
	return control
}

// soundControls are in the order in which people see them.
var soundControls = func() []soundControl {
	decoder := soundChoice(yxc.FuncSurroundDecoder, "Surround decoder",
		func(f *yxc.ZoneFeatures) []string { return f.SurroundDecoderTypes },
		func(z *yxc.ZoneStatus) *string { return &z.SurroundDecoderType }, (*yxc.Client).SetSurroundDecoderType)
	decoder.off = func(f *yxc.ZoneFeatures, z *yxc.ZoneStatus) bool {
		return slices.Contains(f.SoundPrograms, surroundDecoding) && z.SoundProgram != surroundDecoding
	}
	delay := soundChoice(yxc.FuncLinkAudioDelay, "Group delay",
		func(f *yxc.ZoneFeatures) []string { return f.LinkAudioDelays },
		func(z *yxc.ZoneStatus) *string { return &z.LinkAudioDelay }, (*yxc.Client).SetLinkAudioDelay)
	delay.off = func(_ *yxc.ZoneFeatures, z *yxc.ZoneStatus) bool {
		return z.DisableFlags&yxc.DisabledLinkAudioDelay != 0 || z.LinkControl == "stability"
	}
	return []soundControl{
		soundChoice(yxc.FuncSoundProgram, "Sound program",
			func(f *yxc.ZoneFeatures) []string { return f.SoundPrograms },
			func(z *yxc.ZoneStatus) *string { return &z.SoundProgram }, (*yxc.Client).SetSoundProgram),
		decoder,
		soundSwitch(yxc.FuncSurroundAI, "Surround:AI", func(z *yxc.ZoneStatus) **bool { return &z.SurroundAI }, (*yxc.Client).SetSurroundAI),
		soundSwitch(yxc.FuncDirect, "Direct", func(z *yxc.ZoneStatus) **bool { return &z.Direct }, (*yxc.Client).SetDirect),
		soundSwitch(yxc.FuncPureDirect, "Pure Direct", func(z *yxc.ZoneStatus) **bool { return &z.PureDirect }, (*yxc.Client).SetPureDirect),
		soundSwitch(yxc.FuncEnhancer, "Enhancer", func(z *yxc.ZoneStatus) **bool { return &z.Enhancer }, (*yxc.Client).SetEnhancer),
		tone("tone_mode", "Tone", false,
			func(t *yxc.ToneControl) any { return t.Mode }, func(t *yxc.ToneControl, value any) { t.Mode = value.(string) }),
		tone("bass", "Bass", true,
			func(t *yxc.ToneControl) any { return *t.Bass }, func(t *yxc.ToneControl, value any) { t.Bass = new(value.(int)) }),
		tone("treble", "Treble", true,
			func(t *yxc.ToneControl) any { return *t.Treble }, func(t *yxc.ToneControl, value any) { t.Treble = new(value.(int)) }),
		soundSwitch(yxc.FuncExtraBass, "Extra Bass", func(z *yxc.ZoneStatus) **bool { return &z.ExtraBass }, (*yxc.Client).SetExtraBass),
		soundSlider(yxc.FuncSubwooferVolume, "Subwoofer", func(z *yxc.ZoneStatus) **int { return &z.SubwooferVolume }, (*yxc.Client).SetSubwooferVolume),
		soundSlider(yxc.FuncBalance, "Balance", func(z *yxc.ZoneStatus) **int { return &z.Balance }, (*yxc.Client).SetBalance),
		soundSwitch(yxc.FuncMono, "Mono", func(z *yxc.ZoneStatus) **bool { return &z.Mono }, (*yxc.Client).SetMono),
		soundSlider(yxc.FuncDialogueLevel, "Dialogue level", func(z *yxc.ZoneStatus) **int { return &z.DialogueLevel }, (*yxc.Client).SetDialogueLevel),
		soundSlider(yxc.FuncDialogueLift, "Dialogue lift", func(z *yxc.ZoneStatus) **int { return &z.DialogueLift }, (*yxc.Client).SetDialogueLift),
		soundSwitch(yxc.FuncAdaptiveDRC, "Adaptive DRC", func(z *yxc.ZoneStatus) **bool { return &z.AdaptiveDRC }, (*yxc.Client).SetAdaptiveDRC),
		soundChoice(yxc.FuncLinkControl, "Group priority",
			func(f *yxc.ZoneFeatures) []string { return f.LinkControls },
			func(z *yxc.ZoneStatus) *string { return &z.LinkControl }, (*yxc.Client).SetLinkControl),
		delay,
	}
}()

// optionNames are those that people know better than what words makes of their IDs.
var optionNames = map[string]string{
	"auro_3d":          "Auro-3D",
	"dts_neural_x":     "DTS Neural:X",
	"dolby_pl":         "Dolby Pro Logic",
	"dolby_pl2x_movie": "Dolby PLIIx Movie",
	"dolby_pl2x_music": "Dolby PLIIx Music",
	"dolby_pl2x_game":  "Dolby PLIIx Game",
	"dts_neo6_cinema":  "DTS Neo:6 Cinema",
	"dts_neo6_music":   "DTS Neo:6 Music",
	"2ch_stereo":       "2ch Stereo",
	"5ch_stereo":       "5ch Stereo",
	"all_ch_stereo":    "All-Channel Stereo",
	"sci-fi":           "Sci-Fi",
	surroundDecoding:   "Surround Decoder",
	"audio_sync":       "Audio sync",
	"lip_sync":         "Lip sync",
}

// words turns an ID such as village_vanguard into text.
func words(id string) string {
	parts := strings.Split(id, "_")
	for i, part := range parts {
		parts[i] = model.Capitalized(part)
	}
	return strings.Join(parts, " ")
}

// view returns the control for a zone, or false if the zone doesn't have it.
func (s *soundControl) view(d *device, f *yxc.ZoneFeatures, z *yxc.ZoneStatus) (model.SoundControl, bool) {
	control := model.SoundControl{ID: s.id, Name: s.name, Kind: model.SoundSwitch}
	if !f.HasFunc(s.function) || z == nil {
		return control, false
	}
	if control.Value = s.get(z); control.Value == nil {
		return control, false
	}
	switch {
	case s.number:
		limits, ok := f.Range(s.function)
		if !ok || limits.Max <= limits.Min {
			return control, false
		}
		control.Kind = model.SoundSlider
		control.Min, control.Max, control.Step = int(limits.Min), int(limits.Max), max(1, int(limits.Step))
	case s.options != nil:
		control.Kind = model.SoundChoice
		for _, id := range s.options(f) {
			if id == "toggle" { // A command, not a value.
				continue
			}
			name := cmp.Or(optionNames[id], words(id))
			if s.function == yxc.FuncSoundProgram {
				name = cmp.Or(d.names.SoundProgram(id), name)
			}
			control.Options = append(control.Options, model.SoundOption{ID: id, Name: name})
		}
		if len(control.Options) < 2 {
			return control, false // Nothing to choose.
		}
	}
	control.Disabled = !d.online || !z.IsOn() || s.off != nil && s.off(f, z)
	return control, true
}

// sound lists the controls of a zone. mu is held.
func (d *device) sound(f *yxc.ZoneFeatures) []model.SoundControl {
	list := []model.SoundControl{}
	for i := range soundControls {
		if control, ok := soundControls[i].view(d, f, d.live.zones[f.ID].status); ok {
			list = append(list, control)
		}
	}
	return list
}

// soundVersion tells lists of controls apart. It is 0 for an empty one.
func soundVersion(controls []model.SoundControl) int64 {
	if len(controls) == 0 {
		return 0
	}
	sum := fnv.New32a()
	for _, c := range controls {
		_, _ = fmt.Fprint(sum, c.ID, c.Value, c.Disabled, ";")
	}
	return int64(sum.Sum32())
}

// Sound lists the sound settings that a zone has, with what the receiver reported last. It is empty until the receiver
// has answered for the first time.
func (h *House) Sound(zoneID string) ([]model.SoundControl, error) {
	d, key, err := h.findZone(zoneID)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	f, _ := d.features.Zone(key)
	return d.sound(f), nil
}

// SetSound changes a sound setting of a zone. value has the type of model.SoundControl.Value, or is a float64 for a
// slider. While a request is on its way, only the latest value for the same setting counts. It is sent even if ctx ends,
// because those before it have given up for it.
func (h *House) SetSound(ctx context.Context, zoneID, controlID string, value any) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	d, key, err := h.findZone(zoneID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(soundControls, func(s soundControl) bool { return s.id == controlID })
	if i < 0 {
		return errNoSetting
	}
	s := &soundControls[i]
	h.mu.Lock()
	value, err = s.check(d, key, value)
	if err == nil {
		d.sounds[key+"/"+controlID]++
	}
	mine := d.sounds[key+"/"+controlID]
	h.mu.Unlock()
	if err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	if err := d.sounding.take(ctx); err != nil {
		return err
	}
	defer d.sounding.release()
	h.mu.Lock()
	overtaken := d.sounds[key+"/"+controlID] != mine
	h.mu.Unlock()
	if overtaken {
		return nil
	}
	err = h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error {
		err := s.send(ctx, c, key, value)
		if err == nil {
			// While the turn is still held, so that no older answer can come after it.
			h.changeZone(d, key, func(z *yxc.ZoneStatus) {
				if s.get(z) != nil {
					s.set(z, value)
				}
			})
		}
		return err
	})
	// One setting can change others.
	h.mu.Lock()
	d.due.zones = add(d.due.zones, key)
	h.mu.Unlock()
	signal(d.kick)
	return h.explain(err)
}

// check returns the value to send. mu is held.
func (s *soundControl) check(d *device, key string, value any) (any, error) {
	f, _ := d.features.Zone(key)
	status := d.live.zones[key].status
	control, ok := s.view(d, f, status)
	switch {
	case !ok:
		return nil, errNoSetting
	case !d.online:
		return nil, errNoAnswer
	case !status.IsOn():
		return nil, invalid("turn on the zone first")
	case control.Disabled:
		return nil, invalid("the receiver doesn't allow this now")
	}
	switch control.Kind {
	case model.SoundSwitch:
		if on, ok := value.(bool); ok {
			return on, nil
		}
	case model.SoundChoice:
		if id, ok := value.(string); ok && slices.ContainsFunc(control.Options, func(o model.SoundOption) bool { return o.ID == id }) {
			return id, nil
		}
	case model.SoundSlider:
		if whole, ok := value.(int); ok {
			value = float64(whole)
		}
		n, ok := value.(float64)
		if ok && n >= float64(control.Min) && n <= float64(control.Max) && math.Mod(n-float64(control.Min), float64(control.Step)) == 0 {
			return int(n), nil
		}
		return nil, invalid("choose a value from %d to %d", control.Min, control.Max)
	}
	return nil, invalid("choose one of the options")
}

var errNoSetting = invalid("this zone doesn't have this setting. Reload the page")

var errNoAnswer = invalid("the receiver doesn't answer. Check its power and network")

// explain turns what a receiver answered to a request into an error for people.
func (h *House) explain(err error) error {
	switch {
	case yxc.ErrorCode(err) != 0:
		h.log.Info("a receiver refused a request", "error", err)
		return invalid("the receiver doesn't allow this now")
	case errors.Is(err, yxc.ErrUnreachable):
		return errNoAnswer
	default:
		return err
	}
}
