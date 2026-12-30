package house

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// findPresets returns a receiver that has presets, and how many.
func (h *House) findPresets(receiverID string) (*device, int, error) {
	d, err := h.find(receiverID)
	if err != nil {
		return nil, 0, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if d.features == nil || d.features.NetUSB == nil || d.features.NetUSB.Preset.Count == 0 {
		return nil, 0, store.ErrNotFound
	}
	return d, d.features.NetUSB.Preset.Count, nil
}

// Presets lists what is stored in a receiver's network player.
func (h *House) Presets(ctx context.Context, receiverID string) (model.ReceiverPresets, error) {
	d, count, err := h.findPresets(receiverID)
	if err != nil {
		return model.ReceiverPresets{}, err
	}
	stored, err := ask(ctx, h, d, (*yxc.Client).GetPresets)
	if err != nil {
		return model.ReceiverPresets{}, h.explain(err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	presets := model.ReceiverPresets{Items: []model.ReceiverPreset{}, Count: count}
	for _, p := range stored {
		name := strings.TrimSpace(p.Text)
		if name == "" {
			name = "Preset " + strconv.Itoa(p.Num)
		}
		presets.Items = append(presets.Items, model.ReceiverPreset{
			ID: d.id + ":" + strconv.Itoa(p.Num), Number: p.Num, Name: name, Input: p.Input, InputName: d.inputName(p.Input),
		})
	}
	return presets, nil
}

// Preset returns a preset by the ID of a model.PlayItem of the kind preset, which is <receiver ID>:<number>, and the
// receiver that has it.
func (h *House) Preset(ctx context.Context, id string) (receiverID string, preset model.ReceiverPreset, err error) {
	receiverID, _, _ = strings.Cut(id, ":")
	presets, err := h.Presets(ctx, receiverID)
	if err != nil {
		return "", preset, err
	}
	for _, p := range presets.Items {
		if p.ID == id {
			return receiverID, p, nil
		}
	}
	return "", preset, errEmptyPreset
}

// RecallPreset plays a preset in the zone that leads a route, whose input must be the preset's.
func (h *House) RecallPreset(ctx context.Context, zoneID string, number int) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	d, key, err := h.findZone(zoneID)
	if err != nil {
		return err
	}
	err = h.insist(ctx, h.pace.react, func() error {
		return h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.RecallPreset(ctx, key, number) })
	})
	h.mu.Lock()
	d.due.play = true
	h.mu.Unlock()
	signal(d.kick)
	return h.explain(err)
}

const inputNetRadio = "net_radio"

// isPlaying reports whether a preset is what a receiver plays, going by its text.
func isPlaying(p yxc.Preset, play *yxc.PlayInfo) bool {
	names := []string{play.Track, play.Album}
	if play.Input == inputNetRadio { // Stations are the artists of their songs.
		names = append(names, play.Artist)
	}
	text := strings.TrimSpace(p.Text)
	return p.Input == play.Input && text != "" &&
		slices.ContainsFunc(names, func(name string) bool { return strings.TrimSpace(name) == text })
}

var errEmptyPreset = invalid("this preset is empty. Choose another one")

// StorePreset stores what a receiver plays by itself under a number, and replaces what was there.
func (h *House) StorePreset(ctx context.Context, receiverID string, number int) error {
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	d, count, err := h.findPresets(receiverID)
	if err != nil {
		return err
	}
	if number < 1 || number > count {
		return invalid("choose a preset from 1 to %d", count)
	}
	play, err := ask(ctx, h, d, (*yxc.Client).GetPlayInfo)
	if err != nil {
		return h.explain(err)
	}
	h.mu.Lock()
	ours := h.owned[d.id] && play.Input == yxc.InputServer
	h.mu.Unlock()
	switch {
	case play.Playback == yxc.PlaybackStop:
		return invalid("play something first")
	case ours || play.Can(yxc.IsPushed):
		return invalid("receivers can't store yamusi's music. Save a playlist instead")
	}
	slot := func() (yxc.Preset, error) {
		stored, err := ask(ctx, h, d, (*yxc.Client).GetPresets)
		if i := slices.IndexFunc(stored, func(p yxc.Preset) bool { return p.Num == number }); i >= 0 {
			return stored[i], err
		}
		return yxc.Preset{}, err
	}
	before, err := slot()
	if err != nil {
		return h.explain(err)
	}
	h.mu.Lock()
	d.presetResult = nil
	h.mu.Unlock()
	if err := h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.StorePreset(ctx, number) }); err != nil {
		return h.explain(err)
	}
	// Whether it worked comes as an event. Those can get lost, so the list counts, too.
	for begin := h.now(); ; {
		after, err := slot()
		if err != nil {
			return h.explain(err)
		}
		h.mu.Lock()
		result := d.presetResult
		h.mu.Unlock()
		if result != nil && (result.Type != "store" || result.Num != number) {
			result = nil
		}
		late := h.now().Sub(begin) > h.pace.react/2
		switch {
		case after != before, result != nil && result.Result == "success", late && result == nil && isPlaying(after, play):
			h.presetsChanged()
			return nil
		case late && result == nil && after.Input == play.Input:
			// All stations have the same input, so this can still be the old one.
			h.presetsChanged()
			return invalid("the receiver didn't confirm this. Check the preset")
		case result != nil, late:
			h.log.Info("a receiver didn't store a preset", "receiver", d.id, "number", number)
			return invalid("the receiver can't store this")
		}
		if err := pause(ctx, h.pace.step); err != nil {
			return err
		}
	}
}
