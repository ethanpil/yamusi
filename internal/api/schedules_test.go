package api

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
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
