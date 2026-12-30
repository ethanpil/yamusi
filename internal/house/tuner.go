package house

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// Ways to move from the current station with Tuning.Step.
const (
	StepUp         = "up"
	StepDown       = "down"
	StepSearchUp   = "search_up"
	StepSearchDown = "search_down"
	StepStop       = "stop"
)

var tunerSteps = map[string]string{
	StepUp: yxc.TuneUp, StepDown: yxc.TuneDown, StepSearchUp: yxc.TuneSearchUp, StepSearchDown: yxc.TuneSearchDown, StepStop: yxc.TuneCancel,
}

// Tuning says what a tuner should receive.
type Tuning struct {
	// Band is am, fm, or dab. With Preset it matters only if each band has its own presets.
	Band string `json:"band,omitempty"`
	// Frequency is in kHz. 0 goes to the last one of the band.
	Frequency int `json:"frequency,omitempty"`
	// Preset is the number of a stored station, or 0.
	Preset int `json:"preset,omitempty"`
	// Step moves from the current station.
	Step string `json:"step,omitempty"`
}

// ParseTuning reads the ID of a model.PlayItem of the kind tuner, such as <receiver ID>:fm:88500.
func ParseTuning(id string) (receiverID string, t Tuning, err error) {
	parts := strings.Split(id, ":")
	unknown := invalid("choose a station")
	number := 0
	if len(parts) > 2 {
		if number, err = strconv.Atoi(parts[2]); err != nil || number <= 0 {
			return "", t, unknown
		}
	}
	switch {
	case parts[0] == "" || len(parts) < 2:
		return "", t, unknown
	case parts[1] == presetPart && (len(parts) == 3 || len(parts) == 4):
		t.Preset = number
		if len(parts) == 4 {
			t.Band = parts[3]
		}
	case parts[1] != presetPart && len(parts) <= 3:
		t.Band, t.Frequency = parts[1], number
	default:
		return "", t, unknown
	}
	return parts[0], t, nil
}

const presetPart = "preset"

func tunerPresetID(receiverID string, number int, band string) string {
	id := receiverID + ":" + presetPart + ":" + strconv.Itoa(number)
	if band != yxc.BandCommon {
		id += ":" + band
	}
	return id
}

// findTuner returns a receiver that has a tuner.
func (h *House) findTuner(receiverID string) (*device, *yxc.TunerFeatures, error) {
	d, err := h.find(receiverID)
	if err != nil {
		return nil, nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.features == nil || d.features.Tuner == nil {
		return nil, nil, store.ErrNotFound
	}
	return d, d.features.Tuner, nil
}

var bandNames = map[string]string{yxc.BandAM: "AM", yxc.BandFM: "FM", yxc.BandDAB: "DAB"}

func tunerBands(f *yxc.TunerFeatures) []model.TunerBand {
	bands := []model.TunerBand{}
	for _, id := range f.Funcs { // It can name more than bands.
		if bandNames[id] == "" {
			continue
		}
		band := model.TunerBand{ID: id, Name: bandNames[id]}
		if limits, ok := f.Range(id); ok && id != yxc.BandDAB {
			band.Min, band.Max, band.Step = int(limits.Min), int(limits.Max), max(1, int(limits.Step))
		}
		bands = append(bands, band)
	}
	return bands
}

// presetsByBand is the type of presets if each band has its own.
const presetsByBand = "separate"

// presetBands lists what to ask for the presets of all bands.
func presetBands(f *yxc.TunerFeatures) []string {
	if f.Preset.Type != presetsByBand {
		return []string{yxc.BandCommon}
	}
	var bands []string
	for _, band := range tunerBands(f) {
		bands = append(bands, band.ID)
	}
	return bands
}

// presetList returns which list has the presets of a band. If each band has its own, it is the band's, and empty without
// a band.
func presetList(f *yxc.TunerFeatures, band string) string {
	if f.Preset.Type != presetsByBand {
		return yxc.BandCommon
	}
	return band
}

// Tuner returns what the tuner of a receiver can do, with its presets. A receiver without one is store.ErrNotFound.
func (h *House) Tuner(ctx context.Context, receiverID string) (model.Tuner, error) {
	d, f, err := h.findTuner(receiverID)
	if err != nil {
		return model.Tuner{}, err
	}
	tuner := model.Tuner{Bands: tunerBands(f), PresetCount: f.Preset.Count, Presets: []model.TunerPreset{}}
	for _, list := range presetBands(f) {
		stored, err := ask(ctx, h, d, func(c *yxc.Client, ctx context.Context) ([]yxc.TunerPreset, error) {
			return c.GetTunerPresets(ctx, list)
		})
		if err != nil {
			return model.Tuner{}, h.explain(err)
		}
		for _, p := range stored {
			preset := model.TunerPreset{ID: tunerPresetID(d.id, p.Num, list), Number: p.Num, Band: p.Band, Name: p.Text}
			if p.Band != yxc.BandDAB {
				preset.Frequency = p.Frequency
			}
			preset.Name = cmp.Or(preset.Name, stationName(p.Band, preset.Frequency))
			tuner.Presets = append(tuner.Presets, preset)
		}
	}
	return tuner, nil
}

// TuningName is what to call a station of a tuner. For a preset it asks the receiver, but does without an answer.
func (h *House) TuningName(ctx context.Context, receiverID string, t Tuning) string {
	if t.Preset == 0 {
		return stationName(t.Band, t.Frequency)
	}
	if tuner, err := h.Tuner(ctx, receiverID); err == nil {
		for _, p := range tuner.Presets {
			if p.Number == t.Preset && (t.Band == "" || t.Band == p.Band) {
				return p.Name
			}
		}
	}
	return "Preset " + strconv.Itoa(t.Preset)
}

func stationName(band string, kHz int) string {
	name := cmp.Or(bandNames[band], "Tuner")
	if kHz > 0 {
		name += " " + frequency(band, kHz)
	}
	return name
}

func frequency(band string, kHz int) string {
	if band == yxc.BandAM {
		return strconv.Itoa(kHz) + " kHz"
	}
	return fmt.Sprintf("%.2f MHz", float64(kHz)/1000)
}

// tunerState translates what the tuner reports, or returns nil if nobody asked yet.
func tunerState(t *yxc.TunerPlayInfo) *model.TunerState {
	if t == nil || bandNames[t.Band] == "" {
		return nil
	}
	state := &model.TunerState{Band: t.Band, Searching: t.Searching}
	band := map[string]*yxc.TunerBand{yxc.BandAM: t.AM, yxc.BandFM: t.FM}[t.Band]
	switch {
	case t.Band == yxc.BandDAB && t.DAB != nil:
		state.Preset, state.Tuned = t.DAB.Preset, t.DAB.Tuned || strings.TrimSpace(t.DAB.ServiceLabel) != ""
		state.Stereo = t.DAB.AudioMode == "stereo"
		state.Station, state.Text = strings.TrimSpace(t.DAB.ServiceLabel), strings.TrimSpace(t.DAB.DynamicLabel)
		state.Genre = strings.TrimSpace(t.DAB.ProgramType)
	case band != nil:
		state.Frequency, state.Preset, state.Tuned = band.Frequency, band.Preset, band.Tuned
		state.Stereo = band.AudioMode == "stereo"
	}
	if t.Band == yxc.BandFM && t.RDS != nil {
		state.Station, state.Genre = strings.TrimSpace(t.RDS.ProgramService), strings.TrimSpace(t.RDS.ProgramType)
		text, more := strings.TrimSpace(t.RDS.RadioTextA), strings.TrimSpace(t.RDS.RadioTextB)
		state.Text = cmp.Or(text, more)
		if text != "" && more != "" && text != more {
			state.Text = text + " / " + more
		}
	}
	return state
}

// CheckTuning returns an error if a receiver's tuner can't do what is asked. It finds out as much as possible, because
// zones switch to the tuner before Tune, and what they played has ended then.
func (h *House) CheckTuning(ctx context.Context, receiverID string, t Tuning) error {
	d, f, err := h.findTuner(receiverID)
	if err != nil {
		return err
	}
	if t.Step != "" {
		if tunerSteps[t.Step] == "" || t.Preset > 0 || t.Frequency > 0 || t.Band != "" {
			return invalid("choose how to tune")
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if !d.online {
			return errNoAnswer
		}
		return nil
	}
	if t.Preset > 0 {
		if t.Preset > f.Preset.Count {
			return invalid("choose a preset from 1 to %d", f.Preset.Count)
		}
		list := presetList(f, t.Band)
		switch {
		case list == "" || t.Frequency > 0:
			return invalid("choose the band of the preset")
		case !slices.Contains(presetBands(f), list):
			return errNoBand
		case h.isEmptyPreset(ctx, d, list, t.Preset):
			return errEmptyPreset
		}
		return nil
	}
	bands := tunerBands(f)
	i := slices.IndexFunc(bands, func(b model.TunerBand) bool { return b.ID == t.Band })
	switch {
	case i < 0:
		return errNoBand
	case t.Frequency == 0:
		return nil
	case bands[i].Step == 0:
		return invalid("this band has no frequencies. Choose a preset")
	case t.Frequency < bands[i].Min || t.Frequency > bands[i].Max:
		return invalid("choose a frequency from %s to %s", frequency(t.Band, bands[i].Min), frequency(t.Band, bands[i].Max))
	case (t.Frequency-bands[i].Min)%bands[i].Step != 0:
		return invalid("choose a frequency in steps of %s", frequency(t.Band, bands[i].Step))
	}
	return nil
}

// Tune changes what the tuner of a receiver plays, in all zones that hear it. It asks nothing: whoever calls it knows
// who listens. One of the receiver's zones must be on the tuner.
func (h *House) Tune(ctx context.Context, receiverID string, t Tuning) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	if err := h.CheckTuning(ctx, receiverID, t); err != nil {
		return err
	}
	d, f, err := h.findTuner(receiverID)
	if err != nil {
		return err
	}
	h.mu.Lock()
	key := d.tunerZone()
	h.mu.Unlock()
	if key == "" {
		return errNoTuner
	}
	return h.tuned(ctx, d, func() error {
		send := func(request func(context.Context, *yxc.Client) error) error {
			// The tuner can need a moment after a change of the input.
			return h.insist(ctx, h.pace.react, func() error { return h.request(ctx, d, request) })
		}
		if t.Preset > 0 {
			list := presetList(f, t.Band)
			return send(func(ctx context.Context, c *yxc.Client) error { return c.RecallTunerPreset(ctx, key, list, t.Preset) })
		}
		now, err := ask(ctx, h, d, (*yxc.Client).GetTunerPlayInfo)
		if err != nil {
			return err
		}
		if t.Step != "" {
			// Without insisting: an answer that got lost would mean another step.
			return h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return stepTuner(ctx, c, now.Band, t.Step) })
		}
		if now.Band != t.Band {
			if err := send(func(ctx context.Context, c *yxc.Client) error { return c.SetTunerBand(ctx, t.Band) }); err != nil {
				return err
			}
		}
		if t.Frequency == 0 {
			return nil
		}
		return send(func(ctx context.Context, c *yxc.Client) error { return c.SetTunerFrequency(ctx, t.Band, t.Frequency) })
	})
}

// isEmptyPreset returns false if the receiver doesn't tell. It doesn't wait for one that is off the network.
func (h *House) isEmptyPreset(ctx context.Context, d *device, list string, number int) bool {
	h.mu.Lock()
	online := d.online
	h.mu.Unlock()
	if !online {
		return false
	}
	stored, err := ask(ctx, h, d, func(c *yxc.Client, ctx context.Context) ([]yxc.TunerPreset, error) {
		return c.GetTunerPresets(ctx, list)
	})
	return err == nil && !slices.ContainsFunc(stored, func(p yxc.TunerPreset) bool { return p.Num == number })
}

// stepTuner moves from the current station. DAB has only stations, and no frequencies between them.
func stepTuner(ctx context.Context, c *yxc.Client, band, to string) error {
	switch {
	case band != yxc.BandDAB:
		return c.StepTuner(ctx, band, tunerSteps[to])
	case to == StepStop:
		return nil
	default:
		return c.SwitchDABService(ctx, to == StepUp || to == StepSearchUp)
	}
}

var errNoBand = invalid("choose a band that this receiver has")

var errNoTuner = invalid("choose the tuner in this zone first")

// SwitchTunerPreset goes to the next or previous stored station, in all zones that hear the tuner.
func (h *House) SwitchTunerPreset(ctx context.Context, receiverID string, next bool) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	d, _, err := h.findTuner(receiverID)
	if err != nil {
		return err
	}
	return h.tuned(ctx, d, func() error {
		return h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.SwitchTunerPreset(ctx, next) })
	})
}

// StoreTunerPreset stores what the tuner plays under a number, and replaces what was there.
func (h *House) StoreTunerPreset(ctx context.Context, receiverID string, number int) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	d, f, err := h.findTuner(receiverID)
	if err != nil {
		return err
	}
	if number < 1 || number > f.Preset.Count {
		return invalid("choose a preset from 1 to %d", f.Preset.Count)
	}
	h.mu.Lock()
	key, online := d.tunerZone(), d.online
	h.mu.Unlock()
	switch {
	case !online:
		return errNoAnswer
	case key == "":
		return invalid("play the station first")
	}
	err = h.tuned(ctx, d, func() error {
		return h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.StoreTunerPreset(ctx, number) })
	})
	if err == nil {
		h.presetsChanged()
	}
	return err
}

// tuned changes something about the tuner and then looks at it.
func (h *House) tuned(ctx context.Context, d *device, change func() error) error {
	if err := change(); err != nil {
		return h.explain(err)
	}
	if err := h.readTuner(ctx, d); err != nil {
		h.log.Debug("couldn't look at a tuner after a change", "receiver", d.id, "error", err)
		signal(d.kick)
	}
	return nil
}

// tunerZone returns the key of a zone that is on the tuner itself, or "". mu is held.
func (d *device) tunerZone() string {
	if !d.online {
		return ""
	}
	for i := range d.features.Zones {
		key := d.features.Zones[i].ID
		state := d.live.zones[key]
		if state.status != nil && state.status.IsOn() && state.own == yxc.InputTuner {
			return key
		}
	}
	return ""
}

// readTuner reads what the tuner plays, if anybody hears it.
func (h *House) readTuner(ctx context.Context, d *device) error {
	if err := d.reading.take(ctx); err != nil {
		return err
	}
	defer d.reading.release()
	h.mu.Lock()
	key := d.tunerZone()
	h.mu.Unlock()
	if key == "" {
		return nil
	}
	tuner, err := ask(ctx, h, d, (*yxc.Client).GetTunerPlayInfo)
	if err != nil {
		if yxc.ErrorCode(err) != 0 {
			return nil // The next full look tells more.
		}
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	old := d.live
	d.live.tuner = tuner
	if !d.live.like(old) {
		h.changed()
	}
	return nil
}

// presetsChanged tells clients to load presets again.
func (h *House) presetsChanged() {
	if h.options.OnPresets != nil {
		h.options.OnPresets()
	}
}
