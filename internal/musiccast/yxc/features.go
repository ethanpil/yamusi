package yxc

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"math"
	"slices"
)

// How to fetch what an input plays (Input.PlayInfoType).
const (
	PlayInfoNone   = "none"
	PlayInfoTuner  = "tuner"
	PlayInfoNetUSB = "netusb"
	PlayInfoCD     = "cd"
)

// Inputs with a special role.
const (
	InputServer   = "server"
	InputMCLink   = "mc_link"
	InputMainSync = "main_sync"
	InputTuner    = "tuner"
)

// Functions in the system's func_list.
const (
	FuncPartyMode   = "party_mode"
	FuncPartyVolume = "party_volume"
	FuncPartyMute   = "party_mute"
)

// Functions in a zone's func_list. Some are also the ID of the function's range.
const (
	FuncPower              = "power"
	FuncSleep              = "sleep"
	FuncVolume             = "volume"
	FuncMute               = "mute"
	FuncSoundProgram       = "sound_program"
	FuncSurroundAI         = "surround_ai"
	FuncDirect             = "direct"
	FuncPureDirect         = "pure_direct"
	FuncEnhancer           = "enhancer"
	FuncToneControl        = "tone_control"
	FuncBalance            = "balance"
	FuncDialogueLevel      = "dialogue_level"
	FuncDialogueLift       = "dialogue_lift"
	FuncSubwooferVolume    = "subwoofer_volume"
	FuncSignalInfo         = "signal_info"
	FuncPrepareInputChange = "prepare_input_change"
	FuncLinkControl        = "link_control"
	FuncLinkAudioDelay     = "link_audio_delay"
	FuncScene              = "scene"
	FuncCursor             = "cursor"
	FuncMenu               = "menu"
	FuncSurroundDecoder    = "surr_decoder_type"
	FuncExtraBass          = "extra_bass"
	FuncAdaptiveDRC        = "adaptive_drc"
	FuncMono               = "mono"
)

// Features is what a receiver says it can do. Lists keep values that this package doesn't know.
type Features struct {
	System       SystemFeatures       `json:"system"`
	Zones        []ZoneFeatures       `json:"zone"`
	Tuner        *TunerFeatures       `json:"tuner"`
	NetUSB       *NetUSBFeatures      `json:"netusb"`
	Distribution DistributionFeatures `json:"distribution"`
	// Raw is the whole report, including what isn't parsed. ParseFeatures reads it again.
	Raw jsontext.Value `json:"-"`
}

// SystemFeatures is about the receiver as a whole.
type SystemFeatures struct {
	Funcs             []string `json:"func_list"`
	ZoneCount         int      `json:"zone_num"`
	Inputs            []Input  `json:"input_list"`
	Ranges            []Range  `json:"range_step"`
	WebControlURL     string   `json:"web_control_url"`
	SpeakerPatterns   int      `json:"speaker_pattern_num"`
	VideoPresets      int      `json:"video_preset_num"`
	PartyVolumeSteps  []string `json:"party_volume_list"`
	HDMIStandbyModes  []string `json:"hdmi_standby_through_list"`
	BluetoothFeatures struct {
		UpdateCancelable      bool `json:"update_cancelable"`
		TxConnectivityTypeMax int  `json:"tx_connectivity_type_max"`
	} `json:"bluetooth"`
	Sonos struct {
		Zones []struct {
			ID     string   `json:"id"`
			Inputs []string `json:"input_list"`
		} `json:"zone"`
	} `json:"works_with_sonos"`
}

// Input is a source of the receiver.
type Input struct {
	ID string `json:"id"`
	// Linkable is true when linked receivers can hear the input.
	Linkable     bool   `json:"distribution_enable"`
	Renamable    bool   `json:"rename_enable"`
	NeedsAccount bool   `json:"account_enable"`
	PlayInfoType string `json:"play_info_type"`
}

// Range is the set of values that a setting takes.
type Range struct {
	ID   string  `json:"id"`
	Min  float64 `json:"min"`
	Max  float64 `json:"max"`
	Step float64 `json:"step"`
}

// ZoneFeatures is what one zone can do.
type ZoneFeatures struct {
	ID string `json:"id"`
	// ZoneB is true when Zone 2 is a second pair of speakers and not a zone of its own.
	ZoneB                bool     `json:"zone_b"`
	Funcs                []string `json:"func_list"`
	Inputs               []string `json:"input_list"`
	SoundPrograms        []string `json:"sound_program_list"`
	SurroundDecoderTypes []string `json:"surr_decoder_type_list"`
	ToneControlModes     []string `json:"tone_control_mode_list"`
	EqualizerModes       []string `json:"equalizer_mode_list"`
	LinkControls         []string `json:"link_control_list"`
	LinkAudioDelays      []string `json:"link_audio_delay_list"`
	LinkAudioQualities   []string `json:"link_audio_quality_list"`
	Auro3DListeningModes []string `json:"auro_3d_listening_mode_list"`
	AuroMaticPresets     []string `json:"auro_matic_preset_list"`
	AudioSelections      []string `json:"audio_select_list"`
	ActualVolumeModes    []string `json:"actual_volume_mode_list"`
	Ranges               []Range  `json:"range_step"`
	Scenes               int      `json:"scene_num"`
	CursorKeys           []string `json:"cursor_list"`
	MenuKeys             []string `json:"menu_list"`
}

// TunerFeatures is about the radio tuner.
type TunerFeatures struct {
	Funcs []string `json:"func_list"`
	// Ranges holds the frequencies of each band in kHz.
	Ranges []Range `json:"range_step"`
	Preset struct {
		// Type is "common" when all bands share the presets, or "separate".
		Type  string `json:"type"`
		Count int    `json:"num"`
	} `json:"preset"`
}

// NetUSBFeatures is about the network and USB player.
type NetUSBFeatures struct {
	Funcs  []string `json:"func_list"`
	Preset struct {
		Count int `json:"num"`
	} `json:"preset"`
	Recent struct {
		Count int `json:"num"`
	} `json:"recent_info"`
	PlayQueue struct {
		Size int `json:"size"`
	} `json:"play_queue"`
	MCPlaylist struct {
		Size  int `json:"size"`
		Count int `json:"num"`
	} `json:"mc_playlist"`
	NetRadioType string `json:"net_radio_type"`
	Pandora      struct {
		SortOptions []string `json:"sort_option_list"`
	} `json:"pandora"`
	SiriusXM struct {
		APIType string `json:"api_type"`
	} `json:"siriusxm"`
	Tidal struct {
		Mode string `json:"mode"`
	} `json:"tidal"`
	Qobuz struct {
		LoginType string `json:"login_type"`
	} `json:"qobuz"`
}

// DistributionFeatures is about linking receivers. Its methods fill in the defaults for what old
// firmware leaves out.
type DistributionFeatures struct {
	Version           float64  `json:"version"`
	CompatibleClients []int    `json:"compatible_client"`
	ClientMax         int      `json:"client_max"`
	ServerZones       []string `json:"server_zone_list"`
	Surround          struct {
		Version float64         `json:"version"`
		Funcs   []string        `json:"func_list"`
		Master  map[string]bool `json:"master_role"`
		Slave   map[string]bool `json:"slave_role"`
	} `json:"mc_surround"`
}

// GetFeatures returns what the receiver can do. It changes only with a firmware update.
func (c *Client) GetFeatures(ctx context.Context) (*Features, error) {
	const endpoint = "system/getFeatures"
	report, err := c.fetch(ctx, request{endpoint: endpoint})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", endpoint, err)
	}
	features, err := ParseFeatures(report)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", endpoint, err)
	}
	return features, nil
}

// ParseFeatures reads a capability report.
func ParseFeatures(data []byte) (*Features, error) {
	var f Features
	if err := decodeAnswer(data, &f); err != nil {
		return nil, err
	}
	f.Raw = jsontext.Value(clean(data))
	return &f, nil
}

// HasFunc reports whether the receiver as a whole has a function.
func (f *Features) HasFunc(name string) bool { return slices.Contains(f.System.Funcs, name) }

// Zone returns the features of a zone.
func (f *Features) Zone(id string) (*ZoneFeatures, bool) {
	for i := range f.Zones {
		if f.Zones[i].ID == id {
			return &f.Zones[i], true
		}
	}
	return nil, false
}

// ZoneHasFunc reports whether a zone exists and has a function.
func (f *Features) ZoneHasFunc(zone, name string) bool {
	z, ok := f.Zone(zone)
	return ok && z.HasFunc(name)
}

// Input returns what is known about an input.
func (f *Features) Input(id string) (Input, bool) {
	for _, input := range f.System.Inputs {
		if input.ID == id {
			return input, true
		}
	}
	return Input{}, false
}

// IsNetUSB reports whether an input uses the network player, of which a receiver has only one.
func (f *Features) IsNetUSB(input string) bool {
	i, ok := f.Input(input)
	return ok && i.PlayInfoType == PlayInfoNetUSB
}

// HasFunc reports whether the zone has a function.
func (z *ZoneFeatures) HasFunc(name string) bool { return slices.Contains(z.Funcs, name) }

// HasInput reports whether the zone can select an input.
func (z *ZoneFeatures) HasInput(id string) bool { return slices.Contains(z.Inputs, id) }

// Range returns the values that a setting of the zone takes. Its ID is usually the function's.
func (z *ZoneFeatures) Range(id string) (Range, bool) { return findRange(z.Ranges, id) }

// Range returns the frequencies of a band in kHz.
func (t *TunerFeatures) Range(band string) (Range, bool) { return findRange(t.Ranges, band) }

func findRange(ranges []Range, id string) (Range, bool) {
	for _, r := range ranges {
		if r.ID == id {
			return r, true
		}
	}
	return Range{}, false
}

// ZonesThatServe returns the zones that can send their music to other receivers.
func (d *DistributionFeatures) ZonesThatServe() []string {
	if len(d.ServerZones) == 0 {
		return []string{ZoneMain}
	}
	return d.ServerZones
}

// CanServe reports whether a zone can send its music to other receivers.
func (d *DistributionFeatures) CanServe(zone string) bool {
	return slices.Contains(d.ZonesThatServe(), zone)
}

// MaxClients returns how many receivers can be linked to this one.
func (d *DistributionFeatures) MaxClients() int {
	if d.ClientMax <= 0 {
		return 9
	}
	return d.ClientMax
}

// CanLead reports whether the firmware of both receivers lets client follow this one.
func (d *DistributionFeatures) CanLead(client *DistributionFeatures) bool {
	versions := d.CompatibleClients
	if len(versions) == 0 {
		versions = []int{1}
	}
	return slices.Contains(versions, client.majorVersion())
}

func (d *DistributionFeatures) majorVersion() int {
	return max(1, int(math.Floor(d.Version)))
}
