package yxc

import (
	"context"
	"fmt"
	"slices"
	"strconv"
)

// Zones that MusicCast has. Zone B of some receivers is Zone 2 here.
const (
	ZoneMain = "main"
	Zone2    = "zone2"
	Zone3    = "zone3"
	Zone4    = "zone4"
)

var zones = []string{ZoneMain, Zone2, Zone3, Zone4}

// Values of ZoneStatus.Power.
const (
	PowerOn      = "on"
	PowerStandby = "standby"
)

// ModeNoAutoplay keeps SetInput from resuming what a network input played last.
const ModeNoAutoplay = "autoplay_disabled"

// Bits of ZoneStatus.DisableFlags.
const (
	DisabledVolume = 1 << iota
	DisabledMute
	DisabledLinkAudioDelay
)

// ZoneStatus is the state of a zone. A nil field wasn't reported, usually because the zone doesn't
// have the function.
type ZoneStatus struct {
	Power string `json:"power"`
	// Sleep is the setting of the sleep timer in minutes, not the time left.
	Sleep     int    `json:"sleep"`
	Volume    *int   `json:"volume"`
	Mute      *bool  `json:"mute"`
	MaxVolume *int   `json:"max_volume"`
	Input     string `json:"input"`
	InputText string `json:"input_text"`
	// Linkable is true when linked receivers can hear what plays now.
	Linkable            bool   `json:"distribution_enable"`
	SoundProgram        string `json:"sound_program"`
	SurroundDecoderType string `json:"surr_decoder_type"`
	SurroundAI          *bool  `json:"surround_ai"`
	Direct              *bool  `json:"direct"`
	PureDirect          *bool  `json:"pure_direct"`
	Enhancer            *bool  `json:"enhancer"`
	ToneControl         *struct {
		Mode   string `json:"mode"`
		Bass   int    `json:"bass"`
		Treble int    `json:"treble"`
	} `json:"tone_control"`
	Balance          *int   `json:"balance"`
	DialogueLevel    *int   `json:"dialogue_level"`
	DialogueLift     *int   `json:"dialogue_lift"`
	SubwooferVolume  *int   `json:"subwoofer_volume"`
	ExtraBass        *bool  `json:"extra_bass"`
	AdaptiveDRC      *bool  `json:"adaptive_drc"`
	Mono             *bool  `json:"mono"`
	LinkControl      string `json:"link_control"`
	LinkAudioDelay   string `json:"link_audio_delay"`
	LinkAudioQuality string `json:"link_audio_quality"`
	DisableFlags     int    `json:"disable_flags"`
	ActualVolume     *struct {
		Mode  string  `json:"mode"`
		Value float64 `json:"value"`
		Unit  string  `json:"unit"`
	} `json:"actual_volume"`
	// PartyEnable says whether the zone takes part in party mode. FuncStatus.PartyMode says whether
	// party mode is on.
	PartyEnable *bool `json:"party_enable"`
}

// IsOn reports whether the zone is powered on.
func (s *ZoneStatus) IsOn() bool { return s.Power == PowerOn }

// VolumeDisabled reports whether the volume can't be changed right now.
func (s *ZoneStatus) VolumeDisabled() bool { return s.DisableFlags&DisabledVolume != 0 }

// MuteDisabled reports whether mute can't be changed right now.
func (s *ZoneStatus) MuteDisabled() bool { return s.DisableFlags&DisabledMute != 0 }

// SignalInfo describes the sound that a zone plays. Fields are empty when unknown.
type SignalInfo struct {
	Audio struct {
		Error      int    `json:"error"`
		Format     string `json:"format"`
		SampleRate string `json:"fs"`
		// BitDepth and Bitrate aren't in the specification, but aiomusiccast reads them.
		BitDepth string `json:"bit"`
		Bitrate  int    `json:"bitrate"`
	} `json:"audio"`
}

// ToneControl is a change of the tone. Empty fields stay as they are. Bass and treble matter only
// in the mode "manual".
type ToneControl struct {
	Mode   string
	Bass   *int
	Treble *int
}

// zonePath returns the endpoint of an action on a zone. Zone names can come from outside, so it
// accepts only the known ones.
func zonePath(zone, action string) (string, error) {
	if !slices.Contains(zones, zone) {
		return "", fmt.Errorf("%s: %w %q", action, ErrUnknownZone, zone)
	}
	return zone + "/" + action, nil
}

func (c *Client) getZone(ctx context.Context, zone, action string, out any) error {
	path, err := zonePath(zone, action)
	if err != nil {
		return err
	}
	return c.get(ctx, path, "", out)
}

func (c *Client) setZone(ctx context.Context, zone, action, query string) error {
	path, err := zonePath(zone, action)
	if err != nil {
		return err
	}
	return c.set(ctx, path, query)
}

// GetStatus returns the state of a zone.
func (c *Client) GetStatus(ctx context.Context, zone string) (*ZoneStatus, error) {
	var status ZoneStatus
	if err := c.getZone(ctx, zone, "getStatus", &status); err != nil {
		return nil, err
	}
	return &status, nil
}

// GetSignalInfo describes the sound that a zone plays.
func (c *Client) GetSignalInfo(ctx context.Context, zone string) (*SignalInfo, error) {
	var info SignalInfo
	if err := c.getZone(ctx, zone, "getSignalInfo", &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// GetSoundPrograms returns the sound programs that work right now, which can be fewer than
// ZoneFeatures lists (getSoundProgramList).
func (c *Client) GetSoundPrograms(ctx context.Context, zone string) ([]string, error) {
	var answer struct {
		Programs []string `json:"sound_program_list"`
	}
	if err := c.getZone(ctx, zone, "getSoundProgramList", &answer); err != nil {
		return nil, err
	}
	return answer.Programs, nil
}

// SetPower turns a zone on or puts it in standby. The answer comes before the zone is ready.
func (c *Client) SetPower(ctx context.Context, zone string, on bool) error {
	power := PowerStandby
	if on {
		power = PowerOn
	}
	return c.setZone(ctx, zone, "setPower", params("power", power))
}

// SetSleep sets the sleep timer to 30, 60, 90, or 120 minutes. 0 turns it off.
func (c *Client) SetSleep(ctx context.Context, zone string, minutes int) error {
	return c.setZone(ctx, zone, "setSleep", number("sleep", minutes))
}

// SetVolume sets the volume to a raw value within the zone's range.
func (c *Client) SetVolume(ctx context.Context, zone string, volume int) error {
	return c.setZone(ctx, zone, "setVolume", number("volume", volume))
}

// SetMute mutes a zone or ends that.
func (c *Client) SetMute(ctx context.Context, zone string, on bool) error {
	return c.setZone(ctx, zone, "setMute", enable(on))
}

// SetInput selects an input. The mode is ModeNoAutoplay, or "" to leave it to the receiver.
func (c *Client) SetInput(ctx context.Context, zone, input, mode string) error {
	return c.setZone(ctx, zone, "setInput", params("input", input, "mode", mode))
}

// PrepareInputChange lets the receiver get ready for an input before SetInput or browsing.
func (c *Client) PrepareInputChange(ctx context.Context, zone, input string) error {
	return c.setZone(ctx, zone, "prepareInputChange", params("input", input))
}

// SetSoundProgram selects a sound program.
func (c *Client) SetSoundProgram(ctx context.Context, zone, program string) error {
	return c.setZone(ctx, zone, "setSoundProgram", params("program", program))
}

// SetSurroundDecoderType selects the decoder for the sound program "surr_decoder".
func (c *Client) SetSurroundDecoderType(ctx context.Context, zone, decoder string) error {
	return c.setZone(ctx, zone, "setSurroundDecoderType", params("type", decoder))
}

// SetSurroundAI turns Surround:AI on or off. The path is from aiomusiccast.
func (c *Client) SetSurroundAI(ctx context.Context, zone string, on bool) error {
	return c.setZone(ctx, zone, "setSurroundAI", enable(on))
}

// SetDirect turns Direct on or off.
func (c *Client) SetDirect(ctx context.Context, zone string, on bool) error {
	return c.setZone(ctx, zone, "setDirect", enable(on))
}

// SetPureDirect turns Pure Direct on or off.
func (c *Client) SetPureDirect(ctx context.Context, zone string, on bool) error {
	return c.setZone(ctx, zone, "setPureDirect", enable(on))
}

// SetEnhancer turns the enhancer for compressed music on or off.
func (c *Client) SetEnhancer(ctx context.Context, zone string, on bool) error {
	return c.setZone(ctx, zone, "setEnhancer", enable(on))
}

// SetExtraBass turns Extra Bass on or off. The path is from aiomusiccast.
func (c *Client) SetExtraBass(ctx context.Context, zone string, on bool) error {
	return c.setZone(ctx, zone, "setExtraBass", enable(on))
}

// SetAdaptiveDRC turns Adaptive DRC on or off. The path is from aiomusiccast.
func (c *Client) SetAdaptiveDRC(ctx context.Context, zone string, on bool) error {
	return c.setZone(ctx, zone, "setAdaptiveDrc", enable(on))
}

// SetMono turns mono sound on or off. The path is from aiomusiccast.
func (c *Client) SetMono(ctx context.Context, zone string, on bool) error {
	return c.setZone(ctx, zone, "setMono", enable(on))
}

// SetToneControl changes bass, treble, or the mode.
func (c *Client) SetToneControl(ctx context.Context, zone string, tone ToneControl) error {
	query := params("mode", tone.Mode, "bass", optional(tone.Bass), "treble", optional(tone.Treble))
	return c.setZone(ctx, zone, "setToneControl", query)
}

func optional(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

// SetBalance shifts the sound left (negative) or right (positive).
func (c *Client) SetBalance(ctx context.Context, zone string, value int) error {
	return c.setZone(ctx, zone, "setBalance", number("value", value))
}

// SetDialogueLevel sets how loud speech is.
func (c *Client) SetDialogueLevel(ctx context.Context, zone string, value int) error {
	return c.setZone(ctx, zone, "setDialogueLevel", number("value", value))
}

// SetDialogueLift sets how high speech seems to come from.
func (c *Client) SetDialogueLift(ctx context.Context, zone string, value int) error {
	return c.setZone(ctx, zone, "setDialogueLift", number("value", value))
}

// SetSubwooferVolume sets the volume of the subwoofer.
func (c *Client) SetSubwooferVolume(ctx context.Context, zone string, volume int) error {
	return c.setZone(ctx, zone, "setSubwooferVolume", number("volume", volume))
}

// SetLinkControl chooses between speed and stability when linking receivers.
func (c *Client) SetLinkControl(ctx context.Context, zone, control string) error {
	return c.setZone(ctx, zone, "setLinkControl", params("control", control))
}

// SetLinkAudioDelay chooses between lip sync and matching the linked receivers.
func (c *Client) SetLinkAudioDelay(ctx context.Context, zone, delay string) error {
	return c.setZone(ctx, zone, "setLinkAudioDelay", params("delay", delay))
}

// RecallScene applies a scene stored in the receiver. The first one is 1.
func (c *Client) RecallScene(ctx context.Context, zone string, scene int) error {
	return c.setZone(ctx, zone, "recallScene", number("num", scene))
}

// ControlCursor presses a cursor key of the remote control.
func (c *Client) ControlCursor(ctx context.Context, zone, key string) error {
	return c.setZone(ctx, zone, "controlCursor", params("cursor", key))
}

// ControlMenu presses a menu key of the remote control.
func (c *Client) ControlMenu(ctx context.Context, zone, key string) error {
	return c.setZone(ctx, zone, "controlMenu", params("menu", key))
}
