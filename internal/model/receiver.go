package model

// Kinds of sound controls.
const (
	SoundSwitch = "switch"
	SoundSlider = "slider"
	SoundChoice = "choice"
)

// SoundControl is one sound setting of a zone. Clients can show it without knowing what it does.
type SoundControl struct {
	ID   string
	Name string
	// Kind is SoundSwitch, SoundSlider, or SoundChoice.
	Kind string
	// Value is a bool, an int, or the ID of an option.
	Value any
	// Min, Max, and Step are for sliders.
	Min, Max, Step int
	// Options are for choices.
	Options []SoundOption
	// Disabled is true while the receiver takes no change.
	Disabled bool
}

// SoundOption is one value of a choice.
type SoundOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Tuner is what the radio tuner of a receiver can do. The receiver has only one, which all its zones share.
type Tuner struct {
	Bands       []TunerBand   `json:"bands"`
	PresetCount int           `json:"presetCount" doc:"The highest preset number"`
	Presets     []TunerPreset `json:"presets" doc:"The stored stations. Numbers without one are left out"`
}

// TunerBand is a band with its frequencies in kHz.
type TunerBand struct {
	ID   string `json:"id" enum:"am,fm,dab"`
	Name string `json:"name"`
	Min  int    `json:"min,omitempty" doc:"The lowest frequency in kHz. DAB has none"`
	Max  int    `json:"max,omitempty"`
	Step int    `json:"step,omitempty"`
}

// TunerPreset is a station stored in a receiver's tuner.
type TunerPreset struct {
	// ID is the ID of a PlayItem of the kind tuner.
	ID        string `json:"id" doc:"ID of an item of the kind tuner, for schedules and scenes"`
	Number    int    `json:"number"`
	Band      string `json:"band" enum:"am,fm,dab"`
	Frequency int    `json:"frequency,omitempty" doc:"kHz. DAB has none"`
	Name      string `json:"name"`
}

// TunerState is what a tuner receives now.
type TunerState struct {
	Band      string `json:"band" enum:"am,fm,dab"`
	Frequency int    `json:"frequency,omitempty" doc:"kHz. DAB has none"`
	Preset    int    `json:"preset,omitempty" doc:"The number of the preset with this station"`
	Tuned     bool   `json:"tuned" doc:"False if there is no station at this frequency"`
	Searching bool   `json:"searching"`
	Stereo    bool   `json:"stereo"`
	Station   string `json:"station,omitempty" doc:"The name that the station sends"`
	Text      string `json:"text,omitempty" doc:"What the station says about the program"`
	Genre     string `json:"genre,omitempty"`
}

// ReceiverPresets are the presets of a receiver's network player.
type ReceiverPresets struct {
	Items []ReceiverPreset `json:"items" doc:"Numbers without a preset are left out"`
	Count int              `json:"count" doc:"The highest number"`
}

// ReceiverPreset is something that a receiver can play by itself, such as a station.
type ReceiverPreset struct {
	// ID is the ID of a PlayItem of the kind preset.
	ID        string `json:"id" doc:"ID of an item of the kind preset"`
	Number    int    `json:"number"`
	Name      string `json:"name"`
	Input     string `json:"input"`
	InputName string `json:"inputName"`
}
