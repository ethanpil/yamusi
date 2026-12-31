package house

import (
	"cmp"
	"context"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// Source is something that one or more zones hear together: an input of a receiver.
type Source struct {
	// ID is <receiver ID>.<input>. It stays the same while other things play there.
	ID         string
	ReceiverID string
	Input      string
	// Network is true if it is the receiver's network player.
	Network bool
	// ZoneIDs are the zones that hear it, in all receivers.
	ZoneIDs []string
	// Stream describes it for people, as something that the receiver plays by itself. Whoever plays through
	// yamusi replaces it.
	Stream model.Stream
	// ArtVersion changes with the cover that House.Art returns. It is empty if there is none.
	ArtVersion string
}

// Receivers lists the receivers with their live state, in an order that never changes. StreamID of a zone is
// the ID of its Source.
func (h *House) Receivers() []model.Receiver {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.world()
	list := make([]model.Receiver, 0, len(h.devices))
	for _, d := range h.devices {
		list = append(list, h.receiverView(d, w))
	}
	return list
}

// SearchInputs returns the inputs whose names match a text, the best first and up to limit, and how many match. Each
// receiver has its own. Those that can't be reached are left out, and so is yamusi's own music.
func (h *House) SearchInputs(_ context.Context, text string, limit int) (model.Page[model.FoundInput], error) {
	var list []model.FoundInput
	for _, r := range h.Receivers() {
		seen := map[string]bool{yxc.InputServer: true}
		for _, zone := range r.Zones {
			if !r.Online || !zone.Music {
				continue
			}
			for _, input := range zone.Inputs {
				if !seen[input.ID] {
					seen[input.ID] = true
					list = append(list, model.FoundInput{Input: input, ReceiverID: r.ID, ReceiverName: r.Name})
				}
			}
		}
	}
	return store.Named(list, text, limit, func(input model.FoundInput) string { return bothSpellings(input.Name) }), nil
}

var numbered = regexp.MustCompile(`(\pL) ?(\pN)`)

// bothSpellings lets people find "HDMI1" as "HDMI 1", and the other way around.
func bothSpellings(name string) string {
	if !numbered.MatchString(name) {
		return name
	}
	return numbered.ReplaceAllString(name, "$1$2") + " " + numbered.ReplaceAllString(name, "$1 $2")
}

// Receiver returns one receiver, or store.ErrNotFound.
func (h *House) Receiver(id string) (model.Receiver, error) {
	d, err := h.find(id)
	if err != nil {
		return model.Receiver{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.receiverView(d, h.world()), nil
}

// Zone returns one zone, or store.ErrNotFound.
func (h *House) Zone(id string) (model.Zone, error) {
	receiverID, _, _ := strings.Cut(id, ".")
	r, err := h.Receiver(receiverID)
	if err != nil {
		return model.Zone{}, err
	}
	for _, z := range r.Zones {
		if z.ID == id {
			return z, nil
		}
	}
	return model.Zone{}, store.ErrNotFound
}

func (h *House) receiverView(d *device, w *world) model.Receiver {
	r := model.Receiver{
		ID: d.id, Name: d.saved.DisplayName(), Model: d.saved.Model, Host: d.host, Firmware: d.saved.Firmware,
		Icon: cmp.Or(d.saved.Icon, model.IconReceiver), Online: d.online, Problem: d.problem, Zones: []model.Zone{},
	}
	if d.features == nil {
		return r
	}
	for i := range d.features.Zones {
		r.Zones = append(r.Zones, h.zoneView(d, w, &d.features.Zones[i]))
	}
	return r
}

func (h *House) zoneView(d *device, w *world, f *yxc.ZoneFeatures) model.Zone {
	saved := d.savedZone(f.ID)
	owner, z := w.zone(saved.ID)
	zone := model.Zone{
		ID: saved.ID, ReceiverID: d.id, Key: f.ID, Name: saved.DisplayName(), Music: isMusicZone(f),
		FollowsMain: !f.HasInput(yxc.InputServer) && owner.way(z, yxc.InputServer, true) != wayNone,
		MaxVolume:   saved.MaxVolume, AnnounceVolume: saved.AnnounceVolume, DoNotDisturb: saved.DoNotDisturb,
		Inputs: d.inputs(f), Features: slices.Clone(f.Funcs),
	}
	state := d.live.zones[f.ID]
	if s := state.status; s != nil {
		zone.Power, zone.Input = s.IsOn() && d.online, s.Input
		zone.Muted = s.Mute != nil && *s.Mute
		if s.Volume != nil {
			raw := *s.Volume
			if state.wanted != nil {
				raw = *state.wanted
			}
			zone.Volume = volumeRange(f).percent(raw)
		}
		zone.StreamID = w.sound(owner, z).id()
		zone.SoundVersion = soundVersion(d.sound(f))
	}
	if at, ok := h.memory.Sleep[zone.ID]; ok {
		zone.SleepAt = &at
		_, zone.SleepAfterSong = h.memory.SleepSongs[zone.ID]
	}
	return zone
}

// hidden inputs aren't for people: yamusi selects them itself.
var hidden = []string{yxc.InputMCLink, yxc.InputMainSync}

func (d *device) inputs(f *yxc.ZoneFeatures) []model.Input {
	inputs := []model.Input{}
	for _, id := range f.Inputs {
		if known, ok := d.features.Input(id); ok && !slices.Contains(hidden, id) {
			inputs = append(inputs, model.Input{
				ID: id, Name: d.inputName(id), Network: known.PlayInfoType == yxc.PlayInfoNetUSB, Linkable: known.Linkable,
			})
		}
	}
	return inputs
}

func (d *device) inputName(id string) string {
	if name := d.names.Input(id); name != "" {
		return name
	}
	words := strings.ReplaceAll(id, "_", " ")
	for _, short := range []string{"hdmi", "av", "tv", "usb", "cd"} {
		if strings.HasPrefix(words, short) {
			return strings.ToUpper(words)
		}
	}
	return model.Capitalized(words)
}

// Sources lists everything that plays now, and yamusi's own music also while it is paused.
func (h *House) Sources() []Source {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.world()
	list := []Source{}
	for _, s := range w.sources() {
		for _, d := range h.devices {
			if d.id == s.receiver {
				list = append(list, d.source(s, w))
			}
		}
	}
	return list
}

func (d *device) source(s source, w *world) Source {
	now, art := d.playing(s.input)
	out := Source{
		ID: s.id(), ReceiverID: s.receiver, Input: s.input, Network: d.features.IsNetUSB(s.input), ZoneIDs: w.listeners(s), ArtVersion: d.artVersion(art),
	}
	out.Stream = model.Stream{ID: out.ID, ZoneIDs: out.ZoneIDs, State: model.StatePlaying, Now: now, PositionAt: d.polled}
	if play := d.live.play; out.Network && play != nil {
		out.Stream.State = playState(play.Playback)
		if at, ok := play.Position(); ok {
			out.Stream.Position, out.Stream.PositionAt = at.Seconds(), d.live.playAt
		}
		out.Stream.CanSkip, out.Stream.CanPause = play.Can(yxc.CanNext), play.Can(yxc.CanPause)
		out.Stream.Error = model.Sentence(d.live.playError)
		if play.Can(yxc.CanShuffle) {
			out.Stream.Shuffle = play.Shuffle
		}
		if play.Can(yxc.CanRepeat) {
			out.Stream.Repeat = play.Repeat
		}
	}
	if s.input == yxc.InputTuner {
		out.Stream.Tuner = tunerState(d.live.tuner)
		out.Stream.CanSkip = d.features.Tuner != nil && d.features.Tuner.Preset.Count > 0
	}
	return out
}

func playState(playback string) model.PlayState {
	switch playback {
	case yxc.PlaybackStop, "":
		return model.StateStopped
	case yxc.PlaybackPause:
		return model.StatePaused
	default:
		return model.StatePlaying
	}
}

// playing describes what an input plays, and where its cover is.
func (d *device) playing(input string) (now model.NowPlaying, art string) {
	now = model.NowPlaying{Kind: "input", Title: d.inputName(input), Input: input}
	if input == yxc.InputTuner {
		now.Kind = "station"
		if t := tunerState(d.live.tuner); t != nil {
			now.Title, now.Artist = cmp.Or(t.Station, stationName(t.Band, t.Frequency)), t.Text
		}
		return now, ""
	}
	play := d.live.play
	if !d.features.IsNetUSB(input) || play == nil {
		return now, ""
	}
	now.Kind = "service"
	if input == inputNetRadio {
		now.Kind = "station"
	}
	if play.Input != input {
		return now, ""
	}
	if title := firstText(play.Track, play.Artist, play.Album); title != "" {
		now.Title, now.Artist, now.Album = title, play.Artist, play.Album
	}
	if now.Artist == now.Title {
		now.Artist = ""
	}
	if length, ok := play.Duration(); ok {
		now.Duration = length.Seconds()
	}
	return now, d.client.ArtURL(play.ArtRef)
}

func firstText(texts ...string) string {
	for _, text := range texts {
		if text != "" {
			return text
		}
	}
	return ""
}

// scale converts between raw volumes and percent.
type scale struct{ min, max, step int }

func volumeRange(f *yxc.ZoneFeatures) scale {
	r, ok := f.Range(yxc.FuncVolume)
	if !ok || r.Max <= r.Min {
		return scale{0, 100, 1}
	}
	return scale{int(r.Min), int(r.Max), max(1, int(r.Step))}
}

func (s scale) percent(raw int) int {
	p := math.Round(float64(raw-s.min) * 100 / float64(s.max-s.min))
	return int(min(max(p, 0), 100))
}

func (s scale) raw(percent float64) int {
	steps := math.Round(percent / 100 * float64(s.max-s.min) / float64(s.step))
	return min(max(s.min+int(steps)*s.step, s.min), s.max)
}
