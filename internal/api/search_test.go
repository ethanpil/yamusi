package api

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

func TestSearchEverything(t *testing.T) {
	h := newHouseHarness(t)
	_, songs := h.album("Movie night", "Two")
	main := h.a.DeviceID() + ".main"
	h.act("PATCH", "receivers/"+h.b.DeviceID(), map[string]any{"name": "Movie room"})
	for _, name := range []string{"Movie night", "Caffè", "\u05e1\u05e8\u05d8 \u05d1\u05dc\u05d9\u05dc\u05d4"} { // סרט בלילה
		h.want(201, h.send("POST", "scenes", map[string]any{
			"name": name, "icon": model.IconReceiver, "zones": []any{zoneOf(main)}, "item": map[string]any{"kind": "track", "id": songs[0]},
		}))
		h.schedule(map[string]any{
			"name": name, "enabled": false, "weekdays": []string{"monday"}, "start": "07:00",
			"item": map[string]any{"kind": "track", "id": songs[0]}, "zoneIds": []string{main},
		})
		if _, err := h.store.AddAnnouncement(t.Context(), store.Announcement{Name: name, File: name + ".flac", Duration: time.Second}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.store.AddAnnouncement(t.Context(), store.Announcement{File: "unsaved.flac"}); err != nil {
		t.Fatal(err)
	}
	search := func(text, more string) model.SearchResult {
		t.Helper()
		return decode[model.SearchResult](t, h.want(200, h.send("GET", "search?q="+url.QueryEscape(text)+more, nil)))
	}
	if now := search("x", "").Now; time.Since(now).Abs() > time.Minute {
		t.Errorf("the server's time is %v", now)
	}

	for text, want := range map[string]string{
		"movie":                    "Movie night",
		"NIGHT mov":                "Movie night",
		"caffe":                    "Caffè",
		"\u05dc\u05d9\u05dc\u05d4": "\u05e1\u05e8\u05d8 \u05d1\u05dc\u05d9\u05dc\u05d4", // לילה
		"unsaved":                  "",
		strings.Repeat("x", 200):   "",
		"%'\";--*":                 "",
	} {
		found := search(text, "")
		scenes := names(found.Scenes, func(s model.Scene) string { return s.Name })
		schedules := names(found.Schedules, func(s model.Schedule) string { return s.Name })
		announcements := names(found.Announcements, func(a model.Announcement) string { return a.Name })
		if scenes != want || schedules != want || announcements != want {
			t.Errorf("%.30q finds %q, %q, and %q, want %q", text, scenes, schedules, announcements, want)
		}
	}
	found := search("movie", "")
	one := model.Count{Total: 1}
	if want := (model.SearchCounts{Tracks: one, Scenes: one, Schedules: one, Announcements: one}); found.Counts != want {
		t.Errorf("counts = %+v, want %+v", found.Counts, want)
	}
	if found.Scenes[0].ItemName != "Movie night" || len(found.Scenes[0].Zones) != 1 || found.Schedules[0].ItemName != "Movie night" ||
		!strings.HasSuffix(found.Announcements[0].AudioURL, found.Announcements[0].ID+"/audio") {
		t.Errorf("something is missing in %+v, %+v, or %+v", found.Scenes, found.Schedules, found.Announcements)
	}
	if found.Playlists == nil || found.Stations == nil || found.Inputs == nil {
		t.Error("clients must get empty lists")
	}

	// Both receivers have it. Zones 1 and 2 share it, and it counts once.
	for _, text := range []string{"hdmi1", "HDMI 1", "hdmi"} {
		found = search(text, "")
		var at []string
		for _, input := range found.Inputs {
			if input.ID == "hdmi1" {
				at = append(at, input.ReceiverID+" "+input.ReceiverName)
			}
		}
		if len(at) != 2 || at[1] != h.b.DeviceID()+" Movie room" || found.Counts.Inputs.Total != len(found.Inputs) {
			t.Errorf("%s finds %v among %+v", text, at, found.Inputs)
		}
	}
	if limited := search("hdmi", "&limit=1"); len(limited.Inputs) != 1 || limited.Counts.Inputs.Total < 4 {
		t.Errorf("%d inputs of %+v", len(limited.Inputs), limited.Counts.Inputs)
	}
	for _, hidden := range []string{"server", "mc link"} {
		if found := search(hidden, ""); len(found.Inputs) > 0 {
			t.Errorf("%s finds %+v", hidden, found.Inputs)
		}
	}
	h.want(422, h.send("GET", "search?q="+strings.Repeat("x", 201), nil))
	h.want(422, h.send("GET", "search?q=x&limit=101", nil))
}
