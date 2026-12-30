package yxc

import (
	"context"
	"strconv"
	"strings"
)

// Bands of the tuner. BandCommon stands for all of them where they share presets.
const (
	BandCommon = "common"
	BandAM     = "am"
	BandFM     = "fm"
	BandDAB    = "dab"
)

// Ways to change the frequency with StepTuner.
const (
	TuneUp         = "up"
	TuneDown       = "down"
	TuneSearchUp   = "auto_up"
	TuneSearchDown = "auto_down"
	TuneCancel     = "cancel"
)

// TunerPreset is a stored station.
type TunerPreset struct {
	// Num is the number to recall it with. The first one is 1.
	Num  int    `json:"-"`
	Band string `json:"band"`
	// Frequency is in kHz. For DAB it is the station's ID.
	Frequency int    `json:"number"`
	Text      string `json:"text"`
}

// TunerPlayInfo is what the tuner receives. A band is nil when the receiver doesn't have it.
type TunerPlayInfo struct {
	Band       string     `json:"band"`
	Searching  bool       `json:"auto_scan"`
	AutoPreset bool       `json:"auto_preset"`
	AM         *TunerBand `json:"am"`
	FM         *TunerBand `json:"fm"`
	RDS        *struct {
		ProgramType    string `json:"program_type"`
		ProgramService string `json:"program_service"`
		RadioTextA     string `json:"radio_text_a"`
		RadioTextB     string `json:"radio_text_b"`
	} `json:"rds"`
	DAB *struct {
		TunerBand
		ID            int    `json:"id"`
		Status        string `json:"status"`
		ProgramType   string `json:"program_type"`
		ServiceLabel  string `json:"service_label"`
		DynamicLabel  string `json:"dls"`
		EnsembleLabel string `json:"ensemble_label"`
	} `json:"dab"`
}

// TunerBand is the state of one band.
type TunerBand struct {
	// Preset is 0 when the station isn't stored.
	Preset    int    `json:"preset"`
	Frequency int    `json:"freq"`
	Tuned     bool   `json:"tuned"`
	AudioMode string `json:"audio_mode"`
}

// GetTunerPresets returns the stored stations of a band, without the empty numbers. Use BandCommon
// if TunerFeatures says that the bands share presets.
func (c *Client) GetTunerPresets(ctx context.Context, band string) ([]TunerPreset, error) {
	var answer struct {
		Presets []TunerPreset `json:"preset_info"`
	}
	if err := c.get(ctx, "tuner/getPresetInfo", params("band", band), &answer); err != nil {
		return nil, err
	}
	stored := make([]TunerPreset, 0, len(answer.Presets))
	for i, preset := range answer.Presets {
		if isEmptySlot(preset.Band) {
			continue
		}
		preset.Num = i + 1
		preset.Text = strings.TrimSpace(preset.Text)
		stored = append(stored, preset)
	}
	return stored, nil
}

// isEmptySlot recognizes unused numbers in lists of presets and recent items.
func isEmptySlot(source string) bool { return source == "" || source == "unknown" }

// GetTunerPlayInfo returns what the tuner receives.
func (c *Client) GetTunerPlayInfo(ctx context.Context) (*TunerPlayInfo, error) {
	var info TunerPlayInfo
	if err := c.get(ctx, "tuner/getPlayInfo", "", &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// SetTunerBand switches between AM, FM, and DAB.
func (c *Client) SetTunerBand(ctx context.Context, band string) error {
	return c.set(ctx, "tuner/setBand", params("band", band))
}

// SetTunerFrequency tunes AM or FM to a frequency in kHz.
func (c *Client) SetTunerFrequency(ctx context.Context, band string, kHz int) error {
	return c.set(ctx, "tuner/setFreq", params("band", band, "tuning", "direct", "num", strconv.Itoa(kHz)))
}

// StepTuner moves the frequency of AM or FM, for example with TuneSearchUp.
func (c *Client) StepTuner(ctx context.Context, band, tuning string) error {
	return c.set(ctx, "tuner/setFreq", params("band", band, "tuning", tuning))
}

// RecallTunerPreset plays a stored station in a zone, which switches the zone's input.
func (c *Client) RecallTunerPreset(ctx context.Context, zone, band string, num int) error {
	return c.setInZone(ctx, zone, "tuner/recallPreset", "band", band, "num", strconv.Itoa(num))
}

// setInZone calls an endpoint of a player that takes the zone as a parameter.
func (c *Client) setInZone(ctx context.Context, zone, endpoint string, pairs ...string) error {
	if _, err := zonePath(zone, endpoint); err != nil {
		return err
	}
	return c.set(ctx, endpoint, params(append([]string{"zone", zone}, pairs...)...))
}

// SwitchDABService goes to the next or previous station of DAB, which must be the band.
func (c *Client) SwitchDABService(ctx context.Context, next bool) error {
	return c.set(ctx, "tuner/setDabService", params("dir", nextOrPrevious(next)))
}

func nextOrPrevious(next bool) string {
	if next {
		return "next"
	}
	return "previous"
}

// SwitchTunerPreset goes to the next or previous stored station. The input must be the tuner.
func (c *Client) SwitchTunerPreset(ctx context.Context, next bool) error {
	return c.set(ctx, "tuner/switchPreset", params("dir", nextOrPrevious(next)))
}

// StoreTunerPreset stores the current station under a number.
func (c *Client) StoreTunerPreset(ctx context.Context, num int) error {
	return c.set(ctx, "tuner/storePreset", number("num", num))
}
