package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ethanpil/yamusi/internal/model"
)

const (
	receiverA = "receivers/00a0de0000aa"
	mainA     = "00a0de0000aa.main"
	zoneTwoA  = "00a0de0000aa.zone2"
)

func (h *houseHarness) get(path string, into any) {
	h.t.Helper()
	w := h.send(http.MethodGet, path, nil)
	h.want(http.StatusOK, w)
	if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
		h.t.Fatal(err)
	}
}

func TestSoundRoutes(t *testing.T) {
	h := newHouseHarness(t)
	path := "zones/" + mainA + "/sound"
	read := func(id string) map[string]any {
		t.Helper()
		var sound struct{ Controls []map[string]any }
		h.get(path, &sound)
		for _, c := range sound.Controls {
			if c["id"] == id {
				return c
			}
		}
		t.Fatalf("no %s", id)
		return nil
	}
	h.wantProblem("Turn on the zone first.", h.send(http.MethodPut, path+"/bass", map[string]any{"value": 1}))
	h.act(http.MethodPut, "zones/power", map[string]any{"zoneIds": []string{mainA}, "on": true})
	version := h.zone(mainA).SoundVersion
	for id, value := range map[string]any{"bass": -4.0, "enhancer": true, "sound_program": "munich"} {
		h.want(http.StatusNoContent, h.send(http.MethodPut, path+"/"+id, map[string]any{"value": value}))
		if got := read(id); got["value"] != value || got["disabled"] != false {
			t.Errorf("%s: %v", id, got)
		}
	}
	if h.zone(mainA).SoundVersion == version {
		t.Error("the version stayed the same")
	}
	h.wantProblem("Choose a value from -12 to 12.", h.send(http.MethodPut, path+"/bass", map[string]any{"value": 40}))
	for _, value := range []any{nil, []int{1}, 1.5} {
		h.want(http.StatusUnprocessableEntity, h.send(http.MethodPut, path+"/bass", map[string]any{"value": value}))
	}
	h.wantProblem("This zone doesn't have this setting. Reload the page.", h.send(http.MethodPut, path+"/nope", map[string]any{"value": 1}))
	h.want(http.StatusNotFound, h.send(http.MethodGet, "zones/nope/sound", nil))
	var none struct{ Controls []any }
	h.get("zones/00a0de0000bb.zone2/sound", &none)
	if none.Controls == nil || len(none.Controls) != 0 {
		t.Errorf("a zone without settings has %v", none.Controls)
	}
}

func TestTunerRoutes(t *testing.T) {
	h := newHouseHarness(t)
	var tuner model.Tuner
	h.get(receiverA+"/tuner", &tuner)
	if len(tuner.Bands) != 2 || len(tuner.Presets) != 3 {
		t.Fatalf("tuner: %+v", tuner)
	}
	tune := func(content map[string]any, zones ...string) (int, string) {
		content["zoneIds"] = zones
		w := h.send(http.MethodPost, receiverA+"/tuner/tune", content)
		return w.Code, w.Body.String()
	}
	if code, body := tune(map[string]any{"band": "fm", "frequency": 93_900}, mainA, zoneTwoA); code != http.StatusOK {
		t.Fatalf("%d: %s", code, body)
	}
	h.eventually("the station shows", func(s model.State) bool {
		return slices.ContainsFunc(s.Streams, func(s model.Stream) bool { return s.Now.Title == "HARBOR" && s.Tuner.Frequency == 93_900 })
	})
	if code, body := tune(map[string]any{"step": "up"}, mainA); code != http.StatusConflict || !strings.Contains(body, `"together"`) {
		t.Errorf("%d: %s", code, body)
	}
	if code, body := tune(map[string]any{"step": "up"}, mainA, zoneTwoA); code != http.StatusOK {
		t.Errorf("%d: %s", code, body)
	}
	if code, _ := tune(map[string]any{"band": "fm", "frequency": 1}, mainA, zoneTwoA); code != http.StatusUnprocessableEntity {
		t.Errorf("a wrong frequency: %d", code)
	}
	h.want(http.StatusNoContent, h.send(http.MethodPut, receiverA+"/tuner/presets/9", nil))
	h.get(receiverA+"/tuner", &tuner)
	if last := tuner.Presets[len(tuner.Presets)-1]; last.Number != 9 || last.Frequency != 94_100 {
		t.Errorf("stored %+v", last)
	}
	h.want(http.StatusNotFound, h.send(http.MethodGet, "receivers/nope/tuner", nil))
}

func TestReceiverPresetRoutes(t *testing.T) {
	h := newHouseHarness(t)
	var presets model.ReceiverPresets
	h.get(receiverA+"/presets", &presets)
	if len(presets.Items) != 2 || presets.Count != 40 {
		t.Fatalf("presets: %+v", presets)
	}
	h.wantProblem("Play something first.", h.send(http.MethodPut, receiverA+"/presets/3", nil))
	w := h.send(http.MethodPost, "play", map[string]any{
		"zoneIds": []string{mainA}, "item": map[string]any{"kind": "preset", "id": presets.Items[1].ID},
	})
	h.want(http.StatusOK, w)
	h.eventually("the preset plays", func(s model.State) bool {
		return slices.ContainsFunc(s.Streams, func(s model.Stream) bool { return s.State == model.StatePlaying && !s.Owned })
	})
	h.want(http.StatusNoContent, h.send(http.MethodPut, receiverA+"/presets/3", nil))
	h.get(receiverA+"/presets", &presets)
	if len(presets.Items) != 3 || presets.Items[2].Input != "net_radio" {
		t.Errorf("presets: %+v", presets)
	}
}
