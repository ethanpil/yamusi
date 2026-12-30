package yxc

// Event is a change that a receiver announces over UDP. It holds only what changed, so nil means
// "not mentioned". A field that ends in Updated asks to fetch that information again. Events get
// lost, so they never replace polling.
type Event struct {
	// DeviceID is the receiver's unique ID in lowercase.
	DeviceID string       `json:"device_id"`
	System   *SystemEvent `json:"system"`
	Main     *ZoneEvent   `json:"main"`
	Zone2    *ZoneEvent   `json:"zone2"`
	Zone3    *ZoneEvent   `json:"zone3"`
	Zone4    *ZoneEvent   `json:"zone4"`
	Tuner    *TunerEvent  `json:"tuner"`
	NetUSB   *NetUSBEvent `json:"netusb"`
	Dist     *DistEvent   `json:"dist"`
}

// SystemEvent is about the receiver as a whole.
type SystemEvent struct {
	FuncStatusUpdated   bool `json:"func_status_updated"`
	NameTextUpdated     bool `json:"name_text_updated"`
	LocationInfoUpdated bool `json:"location_info_updated"`
}

// ZoneEvent is about a zone.
type ZoneEvent struct {
	Power  *string `json:"power"`
	Input  *string `json:"input"`
	Volume *int    `json:"volume"`
	Mute   *bool   `json:"mute"`
	// StatusUpdated is about everything else in ZoneStatus.
	StatusUpdated     bool `json:"status_updated"`
	SignalInfoUpdated bool `json:"signal_info_updated"`
}

// TunerEvent is about the tuner.
type TunerEvent struct {
	PlayInfoUpdated   bool `json:"play_info_updated"`
	PresetInfoUpdated bool `json:"preset_info_updated"`
}

// NetUSBEvent is about the network and USB player.
type NetUSBEvent struct {
	PlayError *PlayError `json:"play_error"`
	// PlayErrors has bit n set for PlayError n when several happen at once.
	PlayErrors        int            `json:"multiple_play_errors"`
	PlayMessage       string         `json:"play_message"`
	PlayTime          *int           `json:"play_time"`
	PlayInfoUpdated   bool           `json:"play_info_updated"`
	PresetInfoUpdated bool           `json:"preset_info_updated"`
	RecentInfoUpdated bool           `json:"recent_info_updated"`
	ListInfoUpdated   bool           `json:"list_info_updated"`
	PresetControl     *PresetControl `json:"preset_control"`
}

// PresetControl is the result of storing, clearing, or recalling a preset.
type PresetControl struct {
	// Type is "store", "clear", or "recall".
	Type string `json:"type"`
	Num  int    `json:"num"`
	// Result is "success", "error", "empty", or "not_found".
	Result string `json:"result"`
}

// DistEvent is about linked receivers.
type DistEvent struct {
	InfoUpdated bool `json:"dist_info_updated"`
}

// PlayError says why the network player couldn't play. 0 means that there is no error.
type PlayError int

// Play errors.
const (
	PlayErrorNone        PlayError = 0
	PlayErrorAccess      PlayError = 1
	PlayErrorUnavailable PlayError = 2
	PlayErrorMultiple    PlayError = 100
)

var playErrorMeanings = map[PlayError]string{
	PlayErrorNone:        "no error",
	PlayErrorAccess:      "the receiver can't reach the music",
	PlayErrorUnavailable: "the receiver can't play this",
	3:                    "the music service allows no more skips",
	4:                    "the music service ended the session",
	5:                    "a linked receiver can't play music in high resolution",
	6:                    "the music service doesn't know the user",
	7:                    "the music service isn't allowed to play this song",
	8:                    "the music service isn't allowed to play this sample",
	9:                    "the music service isn't allowed to play this genre",
	10:                   "the music service doesn't allow this app",
	11:                   "the music service doesn't allow this use",
	PlayErrorMultiple:    "the receiver reported several problems",
}

// String says in plain words what the error means.
func (e PlayError) String() string {
	if meaning, ok := playErrorMeanings[e]; ok {
		return meaning
	}
	return "the receiver reported an unknown problem"
}

// ParseEvent reads one UDP packet. Receivers cut texts to a length without regard for characters,
// so it accepts broken UTF-8.
func ParseEvent(packet []byte) (*Event, error) {
	var event Event
	if err := decode(packet, &event); err != nil {
		return nil, err
	}
	event.DeviceID = normalizeID(event.DeviceID)
	return &event, nil
}

// Zone returns the part about a zone, or nil.
func (e *Event) Zone(zone string) *ZoneEvent {
	switch zone {
	case ZoneMain:
		return e.Main
	case Zone2:
		return e.Zone2
	case Zone3:
		return e.Zone3
	case Zone4:
		return e.Zone4
	default:
		return nil
	}
}
