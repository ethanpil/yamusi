package yxc

import (
	"context"
	"strings"
)

// DeviceInfo identifies a receiver. The serial number is left out on purpose: nothing needs it.
type DeviceInfo struct {
	Model string `json:"model_name"`
	// DeviceID is the receiver's unique ID in lowercase.
	DeviceID            string  `json:"device_id"`
	Destination         string  `json:"destination"`
	Firmware            float64 `json:"system_version"`
	APIVersion          float64 `json:"api_version"`
	NetModuleGeneration int     `json:"netmodule_generation"`
	NetModuleVersion    string  `json:"netmodule_version"`
	CategoryCode        int     `json:"category_code"`
	OperationMode       string  `json:"operation_mode"`
}

// GetDeviceInfo returns the model, ID, and firmware.
func (c *Client) GetDeviceInfo(ctx context.Context) (*DeviceInfo, error) {
	var info DeviceInfo
	if err := c.get(ctx, "system/getDeviceInfo", "", &info); err != nil {
		return nil, err
	}
	info.DeviceID = normalizeID(info.DeviceID)
	info.NetModuleVersion = strings.TrimSpace(info.NetModuleVersion)
	return &info, nil
}

func normalizeID(id string) string { return strings.ToLower(strings.TrimSpace(id)) }

// FuncStatus holds settings of the receiver as a whole. A nil field wasn't reported.
type FuncStatus struct {
	PartyMode *bool `json:"party_mode"`
	// PartyMute isn't in the specification. The name follows the function's.
	PartyMute        *bool `json:"party_mute"`
	Headphone        *bool `json:"headphone"`
	HDMIOut1         *bool `json:"hdmi_out_1"`
	HDMIOut2         *bool `json:"hdmi_out_2"`
	HDMIOut3         *bool `json:"hdmi_out_3"`
	SpeakerA         *bool `json:"speaker_a"`
	SpeakerB         *bool `json:"speaker_b"`
	SpeakerPattern   *int  `json:"speaker_pattern"`
	Dimmer           *int  `json:"dimmer"`
	AutoPowerStandby *bool `json:"auto_power_standby"`
}

// GetFuncStatus returns the settings of the receiver as a whole, such as party mode.
func (c *Client) GetFuncStatus(ctx context.Context) (*FuncStatus, error) {
	var status FuncStatus
	if err := c.get(ctx, "system/getFuncStatus", "", &status); err != nil {
		return nil, err
	}
	return &status, nil
}

// NamedID is the name that people see for an ID.
type NamedID struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Names holds the names of zones, inputs, and sound programs, as people changed them.
type Names struct {
	Zones         []NamedID `json:"zone_list"`
	Inputs        []NamedID `json:"input_list"`
	SoundPrograms []NamedID `json:"sound_program_list"`
}

// GetNames returns every name (getNameText).
func (c *Client) GetNames(ctx context.Context) (*Names, error) {
	var names Names
	if err := c.get(ctx, "system/getNameText", "", &names); err != nil {
		return nil, err
	}
	return &names, nil
}

// Zone returns the name of a zone, or "".
func (n *Names) Zone(id string) string { return findName(n.Zones, id) }

// Input returns the name of an input, or "".
func (n *Names) Input(id string) string { return findName(n.Inputs, id) }

// SoundProgram returns the name of a sound program, or "".
func (n *Names) SoundProgram(id string) string { return findName(n.SoundPrograms, id) }

func findName(names []NamedID, id string) string {
	for _, name := range names {
		if name.ID == id {
			return name.Text
		}
	}
	return ""
}

// SetPartyMode sends Main's music to the zones set up for party mode, or stops that.
func (c *Client) SetPartyMode(ctx context.Context, on bool) error {
	return c.set(ctx, "system/setPartyMode", enable(on))
}

// StepPartyVolume turns all party zones up or down by one step.
//
// Yamaha's specification predates party_volume. The path and parameter are inferred from the
// function's name and from party_volume_list, which holds "up" and "down". A receiver that has
// something else answers with CodeInvalidRequest.
func (c *Client) StepPartyVolume(ctx context.Context, up bool) error {
	direction := "down"
	if up {
		direction = "up"
	}
	return c.set(ctx, "system/setPartyVolume", params("volume", direction))
}

// SetPartyMute mutes all party zones. Like StepPartyVolume, it is inferred.
func (c *Client) SetPartyMute(ctx context.Context, on bool) error {
	return c.set(ctx, "system/setPartyMute", enable(on))
}

// LocationInfo is the MusicCast home that a receiver was set up in.
type LocationInfo struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Zones            map[string]bool `json:"zone_list"`
	StereoPairStatus string          `json:"stereo_pair_status"`
}

// GetLocationInfo returns the MusicCast home of the receiver.
func (c *Client) GetLocationInfo(ctx context.Context) (*LocationInfo, error) {
	var info LocationInfo
	if err := c.get(ctx, "system/getLocationInfo", "", &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// NetworkStatus is how the receiver is connected. The answer also holds the Wi-Fi key and the
// AirPlay PIN, which are left out on purpose so that they can't leak.
type NetworkStatus struct {
	Name       string `json:"network_name"`
	Connection string `json:"connection"`
	DHCP       bool   `json:"dhcp"`
	IPAddress  string `json:"ip_address"`
	SubnetMask string `json:"subnet_mask"`
	Gateway    string `json:"default_gateway"`
	WiFi       struct {
		Channel int `json:"ch"`
		// Strength is 0 to 100, or -1 without a connection.
		Strength int `json:"strength"`
	} `json:"wireless_lan"`
	MusicCast struct {
		Ready      bool   `json:"ready"`
		DeviceType string `json:"device_type"`
	} `json:"musiccast_network"`
}

// GetNetworkStatus returns how the receiver is connected.
func (c *Client) GetNetworkStatus(ctx context.Context) (*NetworkStatus, error) {
	var status NetworkStatus
	if err := c.get(ctx, "system/getNetworkStatus", "", &status); err != nil {
		return nil, err
	}
	return &status, nil
}
