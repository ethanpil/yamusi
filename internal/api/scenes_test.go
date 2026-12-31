package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/ethanpil/yamusi/internal/model"
)

func (h *houseHarness) scene(content map[string]any) model.Scene {
	h.t.Helper()
	content["name"], content["icon"] = "Dinner", model.IconReceiver
	return decode[model.Scene](h.t, h.want(201, h.send("POST", "scenes", content)))
}

func zoneOf(id string, more ...any) map[string]any {
	z := map[string]any{"zoneId": id}
	for i := 0; i < len(more); i += 2 {
		z[more[i].(string)] = more[i+1]
	}
	return z
}

func TestScenes(t *testing.T) {
	h := newHouseHarness(t)
	album, _ := h.album("One", "Two")
	main, second, other := h.a.DeviceID()+".main", h.a.DeviceID()+".zone2", h.b.DeviceID()+".main"
	item := map[string]any{"kind": "album", "id": album}

	made := h.scene(map[string]any{"item": item, "zones": []any{zoneOf(main, "volume", 30), zoneOf(second, "off", true, "volume", 5), zoneOf(other)}})
	if made.ItemName != "Numbers" || len(made.Zones) != 3 || *made.Zones[0].Volume != 30 || !made.Zones[1].Off || made.Zones[1].Volume != nil {
		t.Errorf("made %+v", made)
	}
	h.outcome("play", map[string]any{"zoneIds": []string{second}, "item": map[string]any{"kind": "input", "id": "hdmi1"}})
	out := h.outcome("scenes/"+made.ID+"/run", map[string]any{})
	h.plays("One")
	if on(h.a) != "main" || on(h.b) != "main" || h.zone(main).Volume != 30 {
		t.Errorf("a %q, b %q, volume %d", on(h.a), on(h.b), h.zone(main).Volume)
	}

	// What plays now becomes a scene.
	draft := decode[model.SceneDraft](t, h.want(200, h.send("POST", "scenes/capture", map[string]any{"zoneIds": []string{main, second, other}})))
	if draft.Item == nil || draft.Item.ID != album || draft.ItemName != "Numbers" || !draft.Zones[1].Off || *draft.Zones[0].Volume != 30 {
		t.Errorf("draft %+v", draft)
	}
	h.scene(map[string]any{"item": draft.Item, "zones": draft.Zones})

	h.act("POST", "undo/"+out.UndoID, nil)
	if on(h.a) != "zone2" || on(h.b) != "" {
		t.Errorf("after undo: a %q, b %q", on(h.a), on(h.b))
	}
	draft = decode[model.SceneDraft](t, h.want(200, h.send("POST", "scenes/capture", map[string]any{"zoneIds": []string{second}})))
	if draft.Item == nil || *draft.Item != (model.PlayItem{Kind: "input", ID: h.a.DeviceID() + ".hdmi1"}) || draft.ItemName == "" {
		t.Errorf("draft of an input %+v", draft)
	}
	h.a.PlayByOtherApp("main", "spotify", "Something", songLength)
	h.eventually("Spotify is on", func(model.State) bool { return h.zone(main).Input == "spotify" })
	draft = decode[model.SceneDraft](t, h.want(200, h.send("POST", "scenes/capture", map[string]any{"zoneIds": []string{main}})))
	if draft.Item != nil || draft.Problem != "Scenes can't start Spotify. Choose something else." {
		t.Errorf("draft of Spotify %+v", draft)
	}
	draft = decode[model.SceneDraft](t, h.want(200, h.send("POST", "scenes/capture", map[string]any{"zoneIds": []string{main, second}})))
	if draft.Item != nil || draft.Problem != "These zones play different things. Choose what to play." {
		t.Errorf("draft of two things %+v", draft)
	}

	list := decode[sceneList](t, h.want(200, h.send("GET", "scenes", nil))).Items
	if len(list) != 2 || list[0].ID != made.ID {
		t.Errorf("list %+v", list)
	}
	changed := decode[model.Scene](t, h.want(200, h.send("PUT", "scenes/"+made.ID, map[string]any{
		"name": " Off ", "icon": model.IconReceiver, "zones": []any{zoneOf(other, "off", true)},
	})))
	if changed.Name != "Off" || changed.Item != nil || changed.ItemName != "" {
		t.Errorf("changed %+v", changed)
	}
	h.want(204, h.send("DELETE", "scenes/"+made.ID, nil))
	for _, request := range []string{"GET scenes/" + made.ID, "DELETE scenes/" + made.ID, "POST scenes/" + made.ID + "/run"} {
		method, path, _ := strings.Cut(request, " ")
		h.want(404, h.send(method, path, map[string]any{}))
	}

	const name = "\u05e1\u05dc\u05d5\u05df 2" // Salon 2. Its number must stay with it in the sentence.
	h.want(200, h.send("PATCH", "receivers/"+h.b.DeviceID(), map[string]any{"name": name}))
	h.b.SetOffline(true)
	h.eventually("the receiver is offline", func(s model.State) bool {
		return slices.ContainsFunc(s.Receivers, func(r model.Receiver) bool { return !r.Online })
	})
	h.wantProblem("\u2068"+name+"\u2069 doesn't answer. Check its power and network.", h.send("POST", "scenes/capture", map[string]any{"zoneIds": []string{other}}))
}

// Everybody who hears the music of a zone that goes off is asked about, before anything changes.
func TestSceneConflict(t *testing.T) {
	h := newHouseHarness(t)
	album, _ := h.album("One", "Two")
	main, second := h.a.DeviceID()+".main", h.a.DeviceID()+".zone2"
	h.outcome("play", map[string]any{"zoneIds": []string{main}, "item": map[string]any{"kind": "album", "id": album}})
	h.plays("One")
	s := h.scene(map[string]any{"item": map[string]any{"kind": "tuner", "id": h.a.DeviceID() + ":fm:93900"}, "zones": []any{zoneOf(second, "volume", 20)}})
	if s.ItemName != "FM 93.90 MHz" {
		t.Errorf("the station is called %q", s.ItemName)
	}
	h.outcome("scenes/"+s.ID+"/run", map[string]any{})
	h.a.SetInputByRemote("zone3", "tuner")
	h.eventually("zone3 is on the tuner", func(model.State) bool { return h.zone(h.a.DeviceID()+".zone3").Input == "tuner" })
	s = h.scene(map[string]any{"item": map[string]any{"kind": "tuner", "id": h.a.DeviceID() + ":fm:88500"}, "zones": []any{zoneOf(second, "volume", 50), zoneOf(main, "off", true)}})
	volume := h.zone(second).Volume
	c := h.conflict(model.ConflictShared, h.send("POST", "scenes/"+s.ID+"/run", map[string]any{}))
	if h.zone(second).Volume != volume || !strings.Contains(on(h.a), "main") {
		t.Error("the question changed something")
	}
	h.wantProblem("Choose one of the options in the conflict.", h.send("POST", "scenes/"+s.ID+"/run", map[string]any{"resolve": "auto"}))
	h.outcome("scenes/"+s.ID+"/run", map[string]any{"resolve": c.Options[0].ID})
	if h.zone(second).Volume != 50 || strings.Contains(on(h.a), "main") {
		t.Errorf("volume %d, on: %s", h.zone(second).Volume, on(h.a))
	}
}

func TestSceneTexts(t *testing.T) {
	h := newHouseHarness(t)
	album, _ := h.album("One")
	main := h.a.DeviceID() + ".main"
	send := func(item any, zones ...any) map[string]any {
		content := map[string]any{"name": "Dinner", "icon": model.IconReceiver, "zones": zones}
		if item != nil {
			content["item"] = item
		}
		return content
	}
	unnamed := send(nil, zoneOf(main, "off", true))
	unnamed["name"] = " "
	play := func(kind, id string) any { return map[string]any{"kind": kind, "id": id} }
	for want, content := range map[string]any{
		"Enter a scene name.":                                unnamed,
		"Choose each zone once.":                             send(nil, zoneOf(main, "off", true), zoneOf(main, "volume", 3)),
		"Choose a zone to play in.":                          send(play("album", album), zoneOf(main, "off", true)),
		"Choose a volume, or something to play.":             send(nil, zoneOf(main)),
		"A zone in this scene was deleted. Reload the page.": send(nil, zoneOf("nope.main", "off", true)),
		"This music was deleted. Choose something else.":     send(play("album", "999"), zoneOf(main)),
		"Choose something else to play.":                     send(play("announcement", "1"), zoneOf(main)),
		"Choose music to play instead.":                      send(play("input", "server"), zoneOf(main)),
		"Choose a frequency from 87.50 MHz to 107.90 MHz.":   send(play("tuner", h.a.DeviceID()+":fm:1000"), zoneOf(main)),
	} {
		h.wantProblem(want, h.send("POST", "scenes", content))
	}
	quiet := h.scene(send(nil, zoneOf(main, "volume", 10)))
	h.wantProblem("Turn on a zone first.", h.send("POST", "scenes/"+quiet.ID+"/run", map[string]any{}))

	// A playlist that is deleted leaves its scene, which says so.
	list, err := h.store.CreatePlaylist(t.Context(), "Evening", nil)
	if err != nil {
		t.Fatal(err)
	}
	s := h.scene(send(play("playlist", list), zoneOf(main)))
	if err := h.store.DeletePlaylist(t.Context(), list); err != nil {
		t.Fatal(err)
	}
	got := decode[model.Scene](t, h.want(200, h.send("GET", "scenes/"+s.ID, nil)))
	if !got.Missing || got.ItemName != "Evening" {
		t.Errorf("got %+v", got)
	}
	h.wantProblem("This music was deleted. Choose something else.", h.send("POST", "scenes/"+s.ID+"/run", map[string]any{}))
	h.want(200, h.send("PUT", "scenes/"+s.ID, send(play("playlist", list), zoneOf(main, "volume", 5))))

	// Without its receiver, a scene has no zones left.
	h.want(204, h.send("DELETE", "receivers/"+h.a.DeviceID(), nil))
	if left := decode[sceneList](t, h.send("GET", "scenes", nil)); len(left.Items) != 0 {
		t.Errorf("left %+v", left)
	}
}

// Schedules and scenes refuse zones that can't hear an input, but what was saved before can still be used and edited.
func TestInputsThatStayOnTheirReceiver(t *testing.T) {
	h := newHouseHarness(t)
	main, second, other := h.a.DeviceID()+".main", h.a.DeviceID()+".zone2", h.b.DeviceID()+".main"
	receiver := decode[model.Receiver](t, h.want(200, h.send("GET", "receivers/"+h.a.DeviceID(), nil))).Name
	input := model.PlayItem{Kind: "input", ID: h.a.DeviceID() + ".airplay"}
	problem := "AirPlay only plays on " + receiver + ". Choose other zones."

	plan := map[string]any{
		"name": "Phone", "enabled": true, "weekdays": []string{"monday"}, "start": "07:00", "length": 30, "item": input, "zoneIds": []string{main, other},
	}
	h.wantProblem(problem, h.send("POST", "schedules", plan))
	plan["zoneIds"] = []string{main, second}
	h.schedule(plan)

	content := func(name string, zones ...any) map[string]any {
		return map[string]any{"name": name, "icon": model.IconReceiver, "item": input, "zones": zones}
	}
	h.wantProblem(problem, h.send("POST", "scenes", content("Phone", zoneOf(main), zoneOf(other))))
	made := h.scene(content("Phone", zoneOf(main), zoneOf(other, "off", true)))
	h.wantProblem(problem, h.send("PUT", "scenes/"+made.ID, content("Phone", zoneOf(main), zoneOf(other))))
	tv := content("TV", zoneOf(main), zoneOf(other))
	tv["item"] = model.PlayItem{Kind: "input", ID: h.a.DeviceID() + ".hdmi1"}
	made = h.scene(tv)
	h.wantProblem(problem, h.send("PUT", "scenes/"+made.ID, content("TV", zoneOf(main), zoneOf(other))))

	old, err := h.store.CreateScene(t.Context(), model.Scene{
		Name: "Old", Icon: model.IconReceiver, Item: &input, ItemName: "AirPlay", Zones: []model.SceneZone{{ZoneID: main}, {ZoneID: other}},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.want(200, h.send("PUT", "scenes/"+old.ID, content("Older", zoneOf(other, "volume", 20), zoneOf(main))))
	c := h.conflict(model.ConflictUnreachable, h.send("POST", "scenes/"+old.ID+"/run", map[string]any{}))
	h.outcome("scenes/"+old.ID+"/run", map[string]any{"resolve": c.Options[0].ID})
	if h.zone(main).Input != "airplay" {
		t.Errorf("Main is on %s", h.zone(main).Input)
	}
	h.wantProblem(problem, h.send("PUT", "scenes/"+old.ID, content("Older", zoneOf(other))))
}
