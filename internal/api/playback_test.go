package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/player"
	"github.com/ethanpil/yamusi/internal/store"
)

// songLength is long enough that no song ends during a test.
const songLength = 100 * time.Second

// fakeMedia serves the same silence for every song. cmd/yamusi tests the real one.
type fakeMedia struct {
	db     *store.Store
	server *httptest.Server
}

func newFakeMedia(t *testing.T, db *store.Store) *fakeMedia {
	silence, clip := audiotest.WAV(8000*int(songLength.Seconds())), audiotest.WAV(8000*3/2)
	m := &fakeMedia{db: db}
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content := silence
		if strings.HasPrefix(r.URL.Path, "/clip/") {
			content = clip
		}
		http.ServeContent(w, r, "music.wav", time.Time{}, bytes.NewReader(content))
	}))
	t.Cleanup(m.server.Close)
	return m
}

func (m *fakeMedia) Track(_ context.Context, q media.TrackRequest) (media.Item, error) {
	return media.Item{URL: m.server.URL + "/" + q.TrackID + "/" + q.Tag, MIME: "audio/wav", Duration: songLength}, nil
}

// station resolves any ID of a station.
func (m *fakeMedia) station(_ context.Context, item model.PlayItem) (*player.Program, error) {
	return &player.Program{From: item.ID, Live: &player.Live{
		Now: model.NowPlaying{Kind: "station", Title: item.ID, StationID: item.ID},
		Media: func(_ context.Context, q player.LiveRequest) (media.Item, error) {
			return media.Item{URL: m.server.URL + "/" + item.ID + "/" + q.Tag, MIME: "audio/wav"}, nil
		},
	}}, nil
}

// Clip is the same recording of 1.5 seconds for every announcement.
func (m *fakeMedia) Clip(_ context.Context, q media.ClipRequest) (media.Item, error) {
	return media.Item{URL: m.server.URL + "/clip/" + q.Tag, MIME: "audio/wav", Duration: 1500 * time.Millisecond}, nil
}

func (*fakeMedia) Prepare(context.Context, media.Item) error { return nil }

func (*fakeMedia) ArtURL(context.Context, string, string, string) (string, error) { return "", nil }

// album adds an album with songs to the library, and returns its ID and theirs.
func (h *houseHarness) album(titles ...string) (id string, songs []string) {
	h.t.Helper()
	ctx := h.t.Context()
	folder, err := h.store.AddMusicFolder(ctx, "/music", "Music")
	if err != nil {
		h.t.Fatal(err)
	}
	var files []store.AudioFile
	for i, title := range titles {
		files = append(files, store.AudioFile{
			Path: title + ".wav", Size: 1, ModTime: time.Unix(1, 0), Title: title, Artist: "Paper Moons", Album: "Numbers",
			Number: i + 1, Duration: songLength.Seconds(), Format: "wav",
		})
	}
	if _, err := h.store.SaveTracks(ctx, folder.ID, files); err != nil {
		h.t.Fatal(err)
	}
	albums, err := h.store.Albums(ctx, store.SortAdded, store.Range{Limit: 1})
	if err != nil {
		h.t.Fatal(err)
	}
	detail, err := h.store.Album(ctx, albums.Items[0].ID)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, track := range detail.Tracks {
		songs = append(songs, track.ID)
	}
	return detail.Album.ID, songs
}

// outcome posts an action that must succeed, and returns what it did.
func (h *houseHarness) outcome(path string, content any) Outcome {
	h.t.Helper()
	out := decode[Outcome](h.t, h.want(200, h.send("POST", path, content)))
	if len(out.Failed)+len(out.Late) > 0 || out.Superseded {
		h.t.Errorf("%s: %+v", path, out)
	}
	return out
}

func (h *houseHarness) conflict(kind string, w *httptest.ResponseRecorder) model.Conflict {
	h.t.Helper()
	conflict := decode[model.Conflict](h.t, h.want(409, w))
	if conflict.Kind != kind || len(conflict.Options) == 0 {
		h.t.Fatalf("got %+v, want a conflict of kind %s", conflict, kind)
	}
	return conflict
}

func (h *houseHarness) state() model.State {
	h.t.Helper()
	state := model.State{Receivers: h.house.Receivers()}
	if err := h.player.Describe(h.t.Context(), &state); err != nil {
		h.t.Fatal(err)
	}
	return state
}

func (h *houseHarness) eventually(what string, ok func(model.State) bool) model.State {
	h.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if state := h.state(); ok(state) {
			return state
		}
	}
	h.t.Fatalf("still waiting until %s: %+v", what, h.state())
	return model.State{}
}

// plays waits until yamusi's only stream plays a song.
func (h *houseHarness) plays(title string) model.Stream {
	h.t.Helper()
	return h.eventually(title+" plays", func(s model.State) bool {
		return len(s.Streams) == 1 && s.Streams[0].Now.Title == title && s.Streams[0].State == model.StatePlaying
	}).Streams[0]
}

func (h *houseHarness) queue(streamID string) (titles string, page QueuePage) {
	h.t.Helper()
	page = decode[QueuePage](h.t, h.want(200, h.send("GET", "streams/"+streamID+"/queue", nil)))
	var list []string
	for _, item := range page.Items {
		list = append(list, item.Track.Title)
	}
	return strings.Join(list, " "), page
}

func TestPlayback(t *testing.T) {
	h := newHouseHarness(t)
	album, songs := h.album("One", "Two", "Three")
	main, other := h.a.DeviceID()+".main", h.b.DeviceID()+".main"
	zones := []string{main}

	h.wantProblem("There is nothing to resume in this zone.", h.send("POST", "control", map[string]any{"zoneIds": zones, "command": "resume"}))
	h.wantProblem("There is nothing to control in this zone.", h.send("POST", "control", map[string]any{"zoneIds": zones, "command": "next"}))
	h.want(404, h.send("POST", "play", map[string]any{"zoneIds": zones, "item": map[string]any{"kind": "album", "id": "nope"}}))
	h.want(422, h.send("POST", "play", map[string]any{"zoneIds": zones, "item": map[string]any{"kind": "album", "id": album}, "mode": "maybe"}))
	h.want(422, h.send("POST", "play", map[string]any{"zoneIds": []string{}, "item": map[string]any{"kind": "album", "id": album}}))
	h.wantProblem("Choose one of the options in the conflict.",
		h.send("POST", "play", map[string]any{"zoneIds": zones, "item": map[string]any{"kind": "album", "id": album}, "resolve": house.ResolveAuto}))
	if on(h.a) != "" {
		t.Fatal("a failed request turned on a zone")
	}

	played := h.outcome("play", map[string]any{"zoneIds": zones, "item": map[string]any{"kind": "album", "id": album, "startTrackId": songs[1]}})
	stream := h.plays("Two")
	if stream.ID != played.StreamID || played.UndoID == "" || !stream.Owned || stream.Queue.Index != 1 || stream.Queue.From != "Numbers" {
		t.Errorf("played %+v: %+v", played, stream)
	}

	control := func(command string, more ...any) {
		t.Helper()
		request := map[string]any{"zoneIds": zones, "command": command}
		for i := 0; i < len(more); i += 2 {
			request[more[i].(string)] = more[i+1]
		}
		h.outcome("control", request)
	}
	control("next")
	h.plays("Three")
	control("previous")
	h.plays("Two")
	control("seek", "position", 60)
	if at := h.plays("Two").Position; at < 60 || at > 70 {
		t.Errorf("at %v after a seek to 60", at)
	}
	h.want(422, h.send("POST", "control", map[string]any{"zoneIds": zones, "command": "seek", "position": -1}))
	control("pause")
	if s := h.state().Streams[0]; s.State != model.StatePaused {
		t.Errorf("after the pause: %+v", s)
	}
	control("resume")
	h.plays("Two")

	// Another receiver joins, and is asked about from then on.
	h.outcome("streams/"+stream.ID+"/zones", map[string]any{"zoneIds": []string{other}})
	h.eventually("both hear it", func(s model.State) bool { return len(s.Streams) == 1 && len(s.Streams[0].ZoneIDs) == 2 })
	h.want(404, h.send("POST", "streams/nope/zones", map[string]any{"zoneIds": []string{other}}))
	skip := map[string]any{"zoneIds": zones, "command": "next"}
	skip["resolve"] = h.conflict(model.ConflictTogether, h.send("POST", "control", skip)).Options[0].ID
	h.outcome("control", skip)
	h.plays("Three")

	// Stopping one leaves the other, and undoing brings both back.
	stopped := h.outcome("zones/stop", map[string]any{"zoneIds": zones})
	h.eventually("one zone is left", func(s model.State) bool {
		return len(s.Streams) == 1 && slices.Equal(s.Streams[0].ZoneIDs, []string{other}) && s.Streams[0].State == model.StatePlaying
	})
	h.outcome("undo/"+stopped.UndoID, nil)
	h.eventually("both are back", func(s model.State) bool { return len(s.Streams) == 1 && len(s.Streams[0].ZoneIDs) == 2 })
	h.wantProblem("It's too late to undo this.", h.send("POST", "undo/"+stopped.UndoID, nil))
}

func TestQueue(t *testing.T) {
	h := newHouseHarness(t)
	album, songs := h.album("One", "Two", "Three", "Four")
	main, other := h.a.DeviceID()+".main", h.b.DeviceID()+".main"
	both := []string{main, other}
	id := h.outcome("play", map[string]any{"zoneIds": both, "item": map[string]any{"kind": "album", "id": album}}).StreamID
	path := "streams/" + id + "/queue"
	want := func(titles string) QueuePage {
		t.Helper()
		got, page := h.queue(id)
		if got != titles || page.Total != len(page.Items) || page.Info.Length != page.Total {
			t.Errorf("queue %q %+v, want %q", got, page.Info, titles)
		}
		return page
	}
	page := want("One Two Three Four")
	entry := func(i int) string { return page.Items[i].ID }

	h.want(200, h.send("POST", path+"/move", map[string]any{"zoneIds": both, "entryId": entry(3), "before": entry(1)}))
	want("One Four Two Three")
	h.want(200, h.send("POST", path+"/move", map[string]any{"zoneIds": both, "entryId": entry(3)}))
	want("One Two Three Four")
	h.want(200, h.send("POST", path+"/remove", map[string]any{"zoneIds": both, "entryIds": []string{entry(1), entry(3)}}))
	want("One Three")
	h.wantProblem("Skip this song before you remove it.", h.send("POST", path+"/remove", map[string]any{"zoneIds": both, "entryIds": []string{entry(0)}}))
	h.want(404, h.send("POST", path+"/remove", map[string]any{"zoneIds": both, "entryIds": []string{"nope"}}))
	h.outcome("play", map[string]any{"zoneIds": both, "item": map[string]any{"kind": "track", "id": songs[3]}, "mode": "next"})
	h.outcome("play", map[string]any{"zoneIds": both, "item": map[string]any{"kind": "track", "id": songs[1]}, "mode": "end"})
	want("One Four Three Two")

	h.want(204, h.send("PATCH", path, map[string]any{"zoneIds": both, "shuffle": true, "repeat": "all"}))
	if _, page := h.queue(id); !page.Info.Shuffle || page.Info.Repeat != "all" || page.Info.Index != 0 {
		t.Errorf("info = %+v", page.Info)
	}
	h.want(204, h.send("PATCH", path, map[string]any{"zoneIds": both, "shuffle": false}))
	page = want("One Four Three Two")
	h.want(422, h.send("PATCH", path, map[string]any{"zoneIds": both, "repeat": "twice"}))

	part := decode[QueuePage](t, h.want(200, h.send("GET", path+"?offset=1&limit=2", nil)))
	if len(part.Items) != 2 || part.Total != 4 || part.Items[0].Track.Title != "Four" {
		t.Errorf("part = %+v", part)
	}
	h.want(404, h.send("GET", "streams/nope/queue", nil))

	h.outcome("control", map[string]any{"zoneIds": both, "command": "jump", "entryId": entry(2)})
	h.plays("Three")
	h.want(404, h.send("POST", "control", map[string]any{"zoneIds": both, "command": "jump"}))

	// One zone alone has to ask, and one answer is good for more changes.
	request := map[string]any{"zoneIds": []string{main}}
	answer := h.conflict(model.ConflictTogether, h.send("POST", path+"/clear", request)).Options[0].ID
	h.want(204, h.send("PATCH", path, map[string]any{"zoneIds": []string{main}, "repeat": "off", "resolve": answer}))
	request["resolve"] = house.ResolveAuto
	h.wantProblem("Choose one of the options in the conflict.", h.send("POST", path+"/clear", request))
	request["resolve"] = answer
	cleared := h.outcome(path+"/clear", request)
	if page := want("Three"); page.Info.RestDuration == nil || *page.Info.RestDuration != 0 {
		t.Errorf("info = %+v", page.Info)
	}
	added := h.outcome("play", map[string]any{"zoneIds": both, "item": map[string]any{"kind": "track", "id": songs[0]}, "mode": "end"})
	if cleared.UndoID == "" || cleared.StreamID != id || cleared.Added || added.UndoID == "" || !added.Added {
		t.Errorf("cleared %+v, added %+v", cleared, added)
	}
	h.wantProblem("The queue has changed since, so this can't be undone.", h.send("POST", "undo/"+cleared.UndoID, nil))
	h.outcome("undo/"+added.UndoID, nil)
	h.outcome("undo/"+cleared.UndoID, nil)
	if page := want("One Four Three Two"); page.Info.Index != 2 || *page.Info.RestDuration != songLength.Seconds() {
		t.Errorf("info = %+v", page.Info)
	}
}

func TestResumablesAndNotices(t *testing.T) {
	h := newHouseHarness(t)
	album, _ := h.album("One", "Two")
	main := h.b.DeviceID() + ".main"
	giveWay := func() model.Resumable {
		t.Helper()
		h.plays("One")
		h.b.SetInputByRemote("main", "hdmi1")
		return h.eventually("the music gives way", func(s model.State) bool { return len(s.Resumable) == 1 }).Resumable[0]
	}
	h.outcome("play", map[string]any{"zoneIds": []string{main}, "item": map[string]any{"kind": "album", "id": album}})
	old := giveWay()
	if old.Reason != fmt.Sprintf("%s switched to HDMI1", h.house.ZoneName(main)) || old.Now.Title != "One" {
		t.Errorf("resumable = %+v", old)
	}
	h.outcome("resumable/"+old.ID+"/resume", map[string]any{})
	old = giveWay()
	h.want(204, h.send("DELETE", "resumable/"+old.ID, nil))
	h.want(404, h.send("DELETE", "resumable/"+old.ID, nil))
	h.want(404, h.send("POST", "resumable/"+old.ID+"/resume", map[string]any{}))

	// Nobody can resume music on a receiver that was removed.
	h.outcome("play", map[string]any{"zoneIds": []string{main}, "item": map[string]any{"kind": "album", "id": album}})
	giveWay()
	h.want(204, h.send("DELETE", "receivers/"+h.b.DeviceID(), nil))
	h.eventually("the resumable goes along", func(s model.State) bool { return len(s.Resumable) == 0 })

	for _, text := range []string{"Skipped one.", "Skipped two.", "Skipped three."} {
		h.player.Notify("warning", text)
	}
	h.want(204, h.send("DELETE", "notices/"+h.state().Notices[1].ID, nil))
	h.want(404, h.send("DELETE", "notices/nope", nil))
	if got := h.state().Notices; len(got) != 2 || got[1].Text != "Skipped three." {
		t.Errorf("notices = %+v", got)
	}
	h.want(204, h.send("DELETE", "notices", nil))
	if got := h.state().Notices; len(got) != 0 {
		t.Errorf("notices = %+v", got)
	}
}
