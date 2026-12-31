package api

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

func (h *houseHarness) schedule(content map[string]any) model.Schedule {
	h.t.Helper()
	return decode[model.Schedule](h.t, h.want(201, h.send("POST", "schedules", content)))
}

func TestSchedules(t *testing.T) {
	h := newHouseHarness(t)
	album, _ := h.album("One", "Two")
	main, second, other := h.a.DeviceID()+".main", h.a.DeviceID()+".zone2", h.b.DeviceID()+".main"
	everyDay := []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"}
	plan := map[string]any{
		"name": " Breakfast ", "enabled": true, "weekdays": everyDay, "start": "07:00", "length": 30, "volume": 25,
		"item": map[string]any{"kind": "album", "id": album}, "zoneIds": []string{other}, "repeat": "all",
	}
	made := h.schedule(plan)
	if made.Name != "Breakfast" || made.ItemName != "Numbers" || made.Next == nil || made.NextEnd.Sub(*made.Next) != 30*time.Minute || made.Weekdays[0] != "monday" {
		t.Errorf("made %+v", made)
	}
	if !slices.Contains(h.topics(), model.TopicSchedules) {
		t.Error("clients don't hear of it")
	}

	// It wakes the zone, sets the volume, and repeats.
	out := h.outcome("schedules/"+made.ID+"/run", map[string]any{})
	h.plays("One")
	if h.zone(other).Volume != 25 || out.UndoID == "" || out.StreamID == "" {
		t.Errorf("volume %d, outcome %+v", h.zone(other).Volume, out)
	}
	if streams, err := h.player.Streams(t.Context()); err != nil || len(streams) != 1 || streams[0].Queue.Repeat != model.RepeatAll {
		t.Errorf("streams %+v and %v", streams, err)
	}
	got := decode[model.Schedule](t, h.want(200, h.send("GET", "schedules/"+made.ID, nil)))
	if !got.Running || got.EndsAt == nil || time.Until(*got.EndsAt) > 30*time.Minute || time.Until(*got.EndsAt) < 29*time.Minute {
		t.Errorf("while it runs: %+v", got)
	}

	// Overlaps, also through the network player that Zone 2 shares with Main.
	plan["name"], plan["zoneIds"] = "Dinner", []string{second}
	h.schedule(plan)
	plan["name"], plan["zoneIds"] = "Party", []string{main}
	h.wantProblem("This overlaps with Dinner. Choose another time or other zones.", h.send("POST", "schedules", plan))
	plan["enabled"] = false
	party := h.schedule(plan)
	h.wantProblem("This overlaps with Dinner. Choose another time or other zones.",
		h.send("PATCH", "schedules/"+party.ID, map[string]any{"enabled": true}))
	h.wantProblem("Turn on this schedule first.", h.send("POST", "schedules/"+party.ID+"/skip", nil))

	next := made.Next.AddDate(0, 0, 1)
	skipped := decode[model.Schedule](t, h.want(200, h.send("POST", "schedules/"+made.ID+"/skip", nil)))
	if skipped.Skipped == nil || !skipped.Skipped.Equal(*made.Next) || !skipped.Next.Equal(next) {
		t.Errorf("skipped %+v", skipped)
	}
	if got := decode[model.Schedule](t, h.want(200, h.send("DELETE", "schedules/"+made.ID+"/skip", nil))); got.Skipped != nil {
		t.Errorf("still skipped: %+v", got)
	}

	list := decode[scheduleList](t, h.want(200, h.send("GET", "schedules", nil)))
	if len(list.Items) != 3 || time.Since(list.Now) > time.Minute {
		t.Errorf("list %+v", list)
	}
	h.want(204, h.send("DELETE", "schedules/"+made.ID, nil))
	for _, request := range []string{"GET ", "DELETE ", "PUT ", "PATCH ", "POST /run", "POST /skip", "DELETE /skip"} {
		method, path, _ := strings.Cut(request, " ")
		h.want(404, h.send(method, "schedules/"+made.ID+path, contentFor(method, plan)))
	}
}

// contentFor returns what a method needs.
func contentFor(method string, plan map[string]any) any {
	switch method {
	case "PUT":
		return plan
	case "PATCH":
		return map[string]any{"enabled": false}
	}
	return map[string]any{}
}

func TestScheduleRefusals(t *testing.T) {
	h := newHouseHarness(t)
	main, second := h.a.DeviceID()+".main", h.a.DeviceID()+".zone2"
	plan := map[string]any{
		"name": "News", "enabled": true, "date": "2020-01-01", "start": "07:00", "end": "08:00",
		"item": map[string]any{"kind": "input", "id": "hdmi1"}, "zoneIds": []string{main},
	}
	h.wantProblem("This time has passed. Choose a later one.", h.send("POST", "schedules", plan))
	delete(plan, "date")
	h.wantProblem("Choose a date or weekdays.", h.send("POST", "schedules", plan))
	plan["weekdays"] = []string{"someday"}
	h.want(422, h.send("POST", "schedules", plan))
	plan["weekdays"], plan["start"] = []string{"monday"}, "7"
	h.want(422, h.send("POST", "schedules", plan))
	plan["start"] = "07:00"
	delete(plan, "end")
	h.wantProblem("This doesn't end by itself. Choose an end time.", h.send("POST", "schedules", plan))

	// Only automation answers questions in advance. People get asked.
	album, songs := h.album("One", "Two")
	h.outcome("play", map[string]any{"zoneIds": []string{main, second}, "item": map[string]any{"kind": "album", "id": album}})
	plan["item"], plan["length"] = map[string]any{"kind": "track", "id": songs[0]}, 5
	one := h.schedule(plan)
	c := h.conflict(model.ConflictShared, h.send("POST", "schedules/"+one.ID+"/run", map[string]any{}))
	h.wantProblem("Choose one of the options in the conflict.",
		h.send("POST", "schedules/"+one.ID+"/run", map[string]any{"resolve": "auto"}))
	if got := decode[model.Schedule](t, h.want(200, h.send("GET", "schedules/"+one.ID, nil))); got.Running {
		t.Error("a question started it")
	}
	h.outcome("schedules/"+one.ID+"/run", map[string]any{"resolve": c.Options[0].ID})
}

// While a schedule waits for an announcement, people choose something for one of its zones. It plays in the others, also if it
// starts a scene.
func TestChosenWhileAScheduleWaits(t *testing.T) {
	h := newHouseHarness(t)
	album, _ := h.album("One", "Two")
	a, b := h.a.DeviceID()+".main", h.b.DeviceID()+".main"
	begin := time.Now()
	h.act("PUT", "zones/input", map[string]any{"zoneIds": []string{a}, "input": "hdmi1"})
	chosen, free, ok := h.player.Reserve([]string{a, b}, begin)
	if !ok || !slices.Equal(chosen, []string{a}) {
		t.Fatalf("chosen: %v, %v", chosen, ok)
	}
	free()
	made := h.scene(map[string]any{"item": map[string]any{"kind": "album", "id": album}, "zones": []any{zoneOf(a), zoneOf(b)}})
	if _, err := h.scenes.Run(t.Context(), made.ID, house.ResolveAuto, a); err != nil {
		t.Fatal(err)
	}
	if on(h.a) != "main" || on(h.b) != "main" || h.a.State().Zones[0].Hears != "input:hdmi1" || h.b.State().Zones[0].Hears == "input:hdmi1" {
		t.Errorf("a %+v, b %+v", h.a.State().Zones[0], h.b.State().Zones[0])
	}
	off := h.scene(map[string]any{"item": map[string]any{"kind": "album", "id": album}, "zones": []any{zoneOf(a), zoneOf(b, "off", true)}})
	if _, err := h.scenes.Run(t.Context(), off.ID, house.ResolveAuto, a); err != nil {
		t.Fatal(err)
	}
	if on(h.a) != "main" || on(h.b) != "" {
		t.Errorf("a %q, b %q", on(h.a), on(h.b))
	}
}

// Schedules leave out zones for which people chose something. This says for every route that has to do with zones whether it is
// such a choice, and a new route fails until somebody decided that.
func TestRoutesThatChoose(t *testing.T) {
	h := newHouseHarness(t)
	album, songs := h.album("One", "Two", "Three")
	a, b, tuner := h.a.DeviceID()+".main", h.b.DeviceID()+".main", h.a.DeviceID()+":fm:88500"
	item := map[string]any{"kind": "album", "id": album}
	zones := func(ids ...string) map[string]any { return map[string]any{"zoneIds": ids} }
	with := func(content map[string]any, key string, value any) map[string]any {
		content = maps.Clone(content)
		content[key] = value
		return content
	}
	var stream, undo string
	play := func(ids ...string) {
		out := h.outcome("play", with(zones(ids...), "item", item))
		stream, undo = out.StreamID, out.UndoID
	}
	entry := func(i int) string {
		_, page := h.queue(stream)
		return page.Items[i].ID
	}
	giveWay := func() {
		play(a)
		h.a.SetInputByRemote("main", "hdmi1")
		h.eventually("the music gave way", func(s model.State) bool { return len(s.Resumable) > 0 })
	}
	resumable := func() string { return "resumable/" + h.state().Resumable[0].ID }
	scene := h.scene(map[string]any{"item": item, "zones": []any{zoneOf(a), zoneOf(b, "off", true)}})
	louder := h.scene(map[string]any{"zones": []any{zoneOf(a, "volume", 20)}})
	schedule := h.schedule(map[string]any{
		"name": "Wake up", "zoneIds": []string{b}, "item": map[string]any{"kind": "track", "id": songs[0]},
		"enabled": true, "start": "07:00", "length": 5, "weekdays": []string{"monday"},
	})
	said, err := h.store.AddAnnouncement(t.Context(), store.Announcement{Name: "Dinner", File: "dinner.flac", Duration: 900 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, r := range h.house.Receivers() {
		for _, z := range r.Zones {
			all = append(all, z.ID)
		}
	}
	slices.Sort(all)
	none := func() {}
	at := func(path string) func() string { return func() string { return path } }
	one := func(content any) func() any { return func() any { return content } }
	decided := map[string]bool{"add-station": true, "update-station": true, "dismiss-notice": true, "dismiss-notices": true} // About no zone.
	for _, test := range []struct {
		id      string
		prepare func()
		method  string
		path    func() string
		content func() any
		want    []string
	}{
		{"play", none, "POST", at("play"), one(with(zones(a), "item", item)), []string{a}},
		{"set-power", none, "PUT", at("zones/power"), one(with(zones(b), "on", true)), []string{b}},
		{"set-zone-power", none, "PUT", at("zones/" + b + "/power"), one(map[string]any{"on": false}), []string{b}},
		{"set-input", none, "PUT", at("zones/input"), one(with(zones(b), "input", "hdmi1")), []string{b}},
		{"set-zone-input", none, "PUT", at("zones/" + b + "/input"), one(map[string]any{"input": "hdmi2"}), []string{b}},
		{"stop-zones", func() { play(a) }, "POST", at("zones/stop"), one(zones(a)), []string{a}},
		{"turn-all-off", none, "POST", at("zones/all-off"), one(nil), all},

		{"control", func() { play(a, b) }, "POST", at("control"), one(with(zones(a, b), "command", "pause")), []string{a, b}},
		{"control", none, "POST", at("control"), one(with(zones(a, b), "command", "pause")), nil}, // It is paused already.
		{"control", none, "POST", at("control"), one(with(zones(a), "command", "next")), nil},     // Yamusi asks about the other zone.
		{"control", none, "POST", at("control"), one(with(zones(a, b), "command", "next")), []string{a, b}},
		{"play", none, "POST", at("play"), one(with(with(zones(a, b), "item", item), "mode", "end")), []string{a, b}},
		{"set-queue-order", none, "PATCH", func() string { return "streams/" + stream + "/queue" }, one(with(zones(a, b), "repeat", "all")), []string{a, b}},
		{"move-in-queue", none, "POST", func() string { return "streams/" + stream + "/queue/move" },
			func() any { return with(zones(a, b), "entryId", entry(3)) }, []string{a, b}},
		{"remove-from-queue", none, "POST", func() string { return "streams/" + stream + "/queue/remove" },
			func() any { return with(zones(a, b), "entryIds", []string{entry(3)}) }, []string{a, b}},
		{"clear-queue", none, "POST", func() string { return "streams/" + stream + "/queue/clear" }, one(zones(a, b)), []string{a, b}},
		{"add-stream-zones", func() { play(a) }, "POST", func() string { return "streams/" + stream + "/zones" }, one(zones(b)), []string{b}},
		{"move-stream", func() { play(a) }, "POST", func() string { return "streams/" + stream + "/move" }, one(with(zones(a), "toZoneIds", []string{b})), []string{a, b}},
		{"undo", func() { h.act("POST", "zones/all-off", nil); play(a) }, "POST", func() string { return "undo/" + undo }, one(nil), nil},
		{"resume-resumable", giveWay, "POST", func() string { return resumable() + "/resume" }, one(map[string]any{}), []string{a}},
		{"dismiss-resumable", giveWay, "DELETE", resumable, one(nil), nil},

		{"tune", none, "POST", at("receivers/" + h.a.DeviceID() + "/tuner/tune"), one(with(zones(a), "preset", 1)), []string{a}},
		{"tune", none, "POST", at("receivers/" + h.a.DeviceID() + "/tuner/tune"), one(with(zones(a), "preset", 2)), []string{a}},
		{"play", none, "POST", at("play"), one(with(zones(a), "item", map[string]any{"kind": "tuner", "id": tuner})), []string{a}},
		{"run-scene", none, "POST", at("scenes/" + scene.ID + "/run"), one(map[string]any{}), []string{a, b}},
		{"run-scene", none, "POST", at("scenes/" + louder.ID + "/run"), one(map[string]any{}), nil}, // Like any volume.
		{"run-schedule", none, "POST", at("schedules/" + schedule.ID + "/run"), one(map[string]any{}), []string{b}},
		// The zones get back what they had, and the schedule waits meanwhile.
		{"play-announcement", none, "POST", at("announcements/" + said.ID + "/play"), one(with(zones(a), "volume", 20)), nil},

		// These change nothing about what zones hear.
		{"set-zone-volume", none, "PUT", at("zones/" + a + "/volume"), one(map[string]any{"volume": 10}), nil},
		{"set-volume", none, "PUT", at("zones/volume"), one(with(zones(a), "volume", 11)), nil},
		{"set-zone-mute", none, "PUT", at("zones/" + a + "/mute"), one(map[string]any{"muted": true}), nil},
		{"set-mute", none, "PUT", at("zones/mute"), one(with(zones(a), "muted", false)), nil},
		{"set-zone-sleep", none, "PUT", at("zones/" + a + "/sleep"), one(map[string]any{"minutes": 60}), nil},
		{"set-sleep", none, "PUT", at("zones/sleep"), one(with(zones(a), "minutes", 0)), nil},
		{"update-zone", none, "PATCH", at("zones/" + a), one(map[string]any{"doNotDisturb": true}), nil},
		{"set-zone-sound", none, "PUT", at("zones/" + a + "/sound/bass"), one(map[string]any{"value": 1}), nil},
	} {
		decided[test.id] = true
		test.prepare()
		path, content := test.path(), test.content()
		begin := time.Now()
		w := h.send(test.method, path, content)
		if asks := w.Code == 409 && test.want == nil; w.Code >= 300 && !asks {
			t.Fatalf("%s %v: %d %s", path, content, w.Code, w.Body)
		}
		var chosen []string
		h.eventually("nothing is in the way", func(model.State) bool {
			found, free, ok := h.player.Reserve([]string{a, b}, begin)
			if chosen = found; ok {
				free()
			}
			return ok
		})
		if !slices.Equal(chosen, test.want) {
			t.Errorf("%s %v: chosen %v, want %v", path, content, chosen, test.want)
		}
	}

	doc := decode[struct {
		Paths map[string]map[string]struct {
			ID        string         `json:"operationId"`
			Tags      []string       `json:"tags"`
			Responses map[string]any `json:"responses"`
		} `json:"paths"`
	}](t, h.want(200, h.send("GET", "openapi.json", nil)))
	for path, methods := range doc.Paths {
		for method, op := range methods {
			about := op.Responses["409"] != nil || slices.Contains(op.Tags, "Zones") || slices.Contains(op.Tags, "Playback")
			if method != "get" && about && !decided[op.ID] {
				t.Errorf("does %s %s (%s) choose something for zones?", method, path, op.ID)
			}
		}
	}
}
