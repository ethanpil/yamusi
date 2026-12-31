package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/config"
	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/library/audiotest"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/check"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/store"
)

// testedHome is a running yamusi with two receivers, whose music and tests are faster than in real life.
type testedHome struct {
	*listener
	app   *app
	cfg   *config.Config
	stop  func()
	a, b  *sim.Receiver
	album model.PlayItem
}

const testSpeed = 10

func newTestedHome(t *testing.T, network int) *testedHome {
	t.Helper()
	if testing.Short() {
		t.Skip("a receiver test takes some seconds")
	}
	if runtime.GOOS != "linux" {
		t.Skip("only Linux has all of 127.0.0.0/8, and linked receivers need different addresses")
	}
	music := t.TempDir()
	for i, title := range []string{"One", "Two"} {
		path := filepath.Join(music, "Numbers", fmt.Sprintf("%d.wav", i+1))
		audiotest.File(t, path, silence(15*time.Minute))
		audiotest.Tag(t, path, map[string]string{"TITLE": title, "ALBUM": "Numbers", "TRACKNUMBER": fmt.Sprint(i + 1)})
	}
	h := &testedHome{cfg: &config.Config{DataDir: t.TempDir(), MusicDirs: []string{music}, HTTPAddr: fmt.Sprintf("127.0.0.1:%d", freePort(t))}}
	for i, fixture := range []string{sim.RXA6A, sim.RXS602} {
		r, err := sim.New(sim.Options{Fixture: fixture, Name: "Secret " + string(rune('A'+i)), Addr: fmt.Sprintf("127.0.%d.%d:0", network, i+1), Speed: testSpeed})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		h.cfg.Receivers = append(h.cfg.Receivers, r.Addr())
		if i == 0 {
			h.a = r
		} else {
			h.b = r
		}
	}
	h.start(t)
	t.Cleanup(func() { h.stop() })
	h.album = model.PlayItem{Kind: "album", ID: firstTrack(t, h.base).AlbumID}
	return h
}

func (h *testedHome) start(t *testing.T) {
	t.Helper()
	h.startAlone(t)
	h.wait("the receivers are there", func(s model.State) bool {
		return len(s.Receivers) == 2 && s.Receivers[0].Online && s.Receivers[1].Online
	})
}

// startAlone doesn't wait for the receivers.
func (h *testedHome) startAlone(t *testing.T) {
	t.Helper()
	a, base, stop := runApp(t, h.cfg)
	a.tests.Speed = testSpeed
	h.app, h.listener = a, &listener{t, base}
	h.stop = func() {
		stop()
		h.stop = func() {}
	}
}

func (h *testedHome) zone(r *sim.Receiver, key string) string { return store.ZoneID(r.DeviceID(), key) }

// play starts the album in Main of both receivers.
func (h *testedHome) play() {
	h.t.Helper()
	zones := []string{h.zone(h.a, "main"), h.zone(h.b, "main")}
	h.post("play", map[string]any{"zoneIds": zones, "item": h.album})
	h.wait("the album plays", func(s model.State) bool {
		return len(s.Streams) == 1 && s.Streams[0].State == model.StatePlaying && len(s.Streams[0].ZoneIDs) == 2
	})
}

func (h *testedHome) test() model.ReceiverTest {
	h.t.Helper()
	var test model.ReceiverTest
	call(h.t, http.StatusOK, "GET", h.base+"/api/v1/receiver-test", nil, &test)
	return test
}

func (h *testedHome) begin(content string) {
	h.t.Helper()
	var test model.ReceiverTest
	call(h.t, http.StatusOK, "POST", h.base+"/api/v1/receiver-test", []byte(content), &test)
	if test.ID == "" || test.State != model.TestPreparing || len(test.Receivers) != 2 || test.StartedAt == nil {
		h.t.Errorf("begun: %+v", test)
	}
}

// question waits for the next question. It returns nil when the test is over.
func (h *testedHome) question(last string) *model.TestQuestion {
	h.t.Helper()
	for deadline := time.Now().Add(80 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		test := h.test()
		if test.State == model.TestDone {
			return nil
		}
		if test.Question != nil && test.Question.ID != last {
			return test.Question
		}
	}
	h.t.Fatalf("the test doesn't end: %+v", h.test())
	return nil
}

func (h *testedHome) answer(id, answer string) {
	h.t.Helper()
	content := fmt.Sprintf(`{"questionId":%q,"answer":%q}`, id, answer)
	call(h.t, http.StatusNoContent, "POST", h.base+"/api/v1/receiver-test/answer", []byte(content), nil)
}

// finish answers all questions, and returns the test when it is over.
func (h *testedHome) finish(answer string) model.ReceiverTest {
	h.t.Helper()
	for q := h.question(""); q != nil; q = h.question(q.ID) {
		h.answer(q.ID, answer)
	}
	return h.test()
}

// look notes what people would notice about a receiver.
func look(r *sim.Receiver) map[string]string {
	out := map[string]string{}
	for _, z := range r.State().Zones {
		out[z.ID] = fmt.Sprint(z.On, z.Input, z.Volume, z.Mute)
	}
	return out
}

func (h *testedHome) wantSame(what string, before, now map[string]string) {
	h.t.Helper()
	if !maps.Equal(before, now) {
		h.t.Errorf("%s: %v, was %v", what, now, before)
	}
}

// resume goes on with the album, and checks that both zones play it with the whole queue.
func (h *testedHome) resume() {
	h.t.Helper()
	state := h.wait("the queue can be resumed", func(s model.State) bool { return len(s.Resumable) == 1 && s.Test == nil })
	if r := state.Resumable[0]; r.Reason != "A receiver test stopped this" || r.Now.Title != "One" {
		h.t.Errorf("resumable %+v", r)
	}
	h.post("resumable/"+state.Resumable[0].ID+"/resume", map[string]any{})
	state = h.wait("the album goes on", func(s model.State) bool {
		return len(s.Streams) == 1 && s.Streams[0].Owned && s.Streams[0].State == model.StatePlaying && len(s.Streams[0].ZoneIDs) == 2
	})
	if s := state.Streams[0]; s.Now.Title != "One" || s.Queue.Length != 2 {
		h.t.Errorf("stream %+v with queue %+v", s, s.Queue)
	}
	first, second := h.a.State().Zone("main").Hears, h.b.State().Zone("main").Hears
	if first != second || !strings.Contains(first, "/media/") {
		h.t.Errorf("the zones hear %q and %q", first, second)
	}
	for _, r := range []*sim.Receiver{h.a, h.b} {
		if n := r.State().MaxParallel; n > 1 {
			h.t.Errorf("%d requests at once", n)
		}
	}
}

func outcomes(test model.ReceiverTest) map[string]int {
	n := map[string]int{}
	for _, r := range test.Results {
		n[r.Outcome]++
	}
	return n
}

// private finds what a public report must not hold.
var private = regexp.MustCompile(`(?i)00a0de|simulated|secret|numbers|\d+\.\d+\.\d+\.\d+|uuid|media/`)

// TestReceiverTest runs a whole test while people, a schedule, and a sleep timer want the same zones.
func TestReceiverTest(t *testing.T) {
	h := newTestedHome(t, 21)
	h.play()
	aMain, aZone2, bMain := h.zone(h.a, "main"), h.zone(h.a, "zone2"), h.zone(h.b, "main")
	call(t, http.StatusOK, "PATCH", h.base+"/api/v1/receivers/"+h.a.DeviceID(), []byte(`{"name":"Secret Lair"}`), nil)
	h.a.SetPowerByRemote("zone2", true)
	h.wait("Zone 2 is on", func(s model.State) bool { return zoneOf(s, aZone2).Power })
	call(t, http.StatusNoContent, "PUT", h.base+"/api/v1/zones/"+aZone2+"/sleep", []byte(`{"minutes":1}`), nil)
	timer := time.Now().Add(time.Minute)
	due := time.Now().Add(time.Minute).Truncate(time.Minute)
	plan := model.SchedulePlan{
		Name: "Dinner", Enabled: true, Start: due.Format("15:04"), Date: due.Format(time.DateOnly), Length: 60, Repeat: model.RepeatAll,
		Item: &h.album, ZoneIDs: []string{bMain},
	}
	content, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	call(t, http.StatusCreated, "POST", h.base+"/api/v1/schedules", content, nil)

	h.begin(`{}`)
	q := h.question("")
	if q == nil {
		t.Fatalf("no question: %+v", h.test())
	}
	if !strings.HasPrefix(q.Text, "Do you hear quiet beeps in ") || time.Until(q.EndsAt) < time.Minute {
		t.Errorf("question %+v", q)
	}
	if s := h.state(); s.Test == nil || s.Test.State != model.TestRunning || !s.Test.Asks || len(s.Streams) > 0 && s.Streams[0].Owned {
		t.Errorf("state %+v, streams %+v", s.Test, s.Streams)
	}
	h.a.ForgetCalls()
	h.b.ForgetCalls()

	resumable := h.state().Resumable
	if len(resumable) != 1 {
		t.Fatalf("resumable %+v", resumable)
	}
	zones := fmt.Sprintf(`"zoneIds":[%q,%q]`, aMain, bMain)
	item := fmt.Sprintf(`"item":{"kind":"album","id":%q}`, h.album.ID)
	for _, c := range [][3]string{
		{"POST", "receiver-test", `{}`},
		{"POST", "play", "{" + zones + "," + item + "}"},
		{"POST", "control", "{" + zones + `,"command":"pause"}`},
		{"POST", "zones/stop", "{" + zones + "}"},
		{"POST", "zones/all-off", ""},
		{"PUT", "zones/" + aMain + "/power", `{"on":false}`},
		{"PUT", "zones/" + aMain + "/volume", `{"volume":10}`},
		{"PUT", "zones/" + aMain + "/mute", `{"muted":true}`},
		{"PUT", "zones/" + aMain + "/input", `{"input":"hdmi1"}`},
		{"PUT", "zones/power", "{" + zones + `,"on":false}`},
		{"PUT", "zones/volume", "{" + zones + `,"volume":10}`},
		{"PUT", "zones/mute", "{" + zones + `,"muted":true}`},
		{"PUT", "zones/input", "{" + zones + fmt.Sprintf(`,"receiverId":%q,"input":"hdmi1"}`, h.a.DeviceID())},
		{"PUT", "zones/" + aMain + "/sound/sound_program", `{"value":"straight"}`},
		{"POST", "receivers/" + h.a.DeviceID() + "/tuner/tune", "{" + zones + `,"band":"fm","frequency":88500}`},
		{"POST", "resumable/" + resumable[0].ID + "/resume", `{}`},
	} {
		var problem struct{ Detail string }
		call(t, http.StatusLocked, c[0], h.base+"/api/v1/"+c[1], []byte(c[2]), &problem)
		if problem.Detail != "A receiver test is running. Stop it, or wait until it ends." {
			t.Errorf("%s: %q", c[1], problem.Detail)
		}
	}

	// The test waits for the answer, so whatever the receivers get now comes from elsewhere.
	time.Sleep(max(time.Until(due), time.Until(timer)) + 2*time.Second)
	for _, r := range []*sim.Receiver{h.a, h.b} {
		if calls := r.Calls(); len(calls) > 0 {
			t.Errorf("%d requests during the test, the first is %+v", len(calls), calls[0])
		}
	}
	if !strings.HasPrefix(q.ID, h.test().ID) {
		t.Errorf("question %q could be one of another test", q.ID)
	}
	h.answer("t0-q1", "no") // An old question.
	h.answer(q.ID, "yes")
	h.answer(q.ID, "no") // Too late.
	test := h.finish("yes")
	if test.Outcome != model.TestPassed || test.Problem != "" || test.EndedAt == nil || test.Current != nil || outcomes(test)["passed"] < 10 {
		t.Errorf("test %+v", test)
	}
	if found := private.FindString(test.Report); found != "" || !strings.Contains(test.Report, "RX-A6A") {
		t.Errorf("the report has %q:\n%s", found, test.Report)
	}
	if !slices.ContainsFunc(test.Results, func(r model.TestResult) bool { return strings.Contains(r.Receiver, "Secret Lair") }) {
		t.Errorf("results without names: %+v", test.Results)
	}

	h.wait("the timer turns Zone 2 off, and the schedule starts", func(s model.State) bool {
		return !zoneOf(s, aZone2).Power && slices.ContainsFunc(s.Streams, func(s model.Stream) bool { return s.Owned && slices.Equal(s.ZoneIDs, plan.ZoneIDs) })
	})
	h.post("zones/stop", map[string]any{"zoneIds": plan.ZoneIDs})
}

func zoneOf(s model.State, id string) model.Zone {
	for _, r := range s.Receivers {
		for _, z := range r.Zones {
			if z.ID == id {
				return z
			}
		}
	}
	return model.Zone{}
}

func TestReceiverTestWithoutAnswers(t *testing.T) {
	h := newTestedHome(t, 22)
	h.play()
	a, b := look(h.a), look(h.b)
	delete(b, "main") // It goes off with the link, which yamusi woke it for.
	h.begin(`{"unattended":true}`)
	test := h.finish("yes")
	n := outcomes(test)
	if test.Outcome != model.TestPassed || n["skipped"] == 0 || n["passed"] == 0 || n["failed"] > 0 {
		t.Errorf("test %+v", test)
	}
	h.wantSame("receiver a", a, look(h.a))
	now := look(h.b)
	delete(now, "main")
	h.wantSame("receiver b", b, now)
	h.resume()

	// Another one can follow. Now nobody listens after all.
	h.begin(`{}`)
	if test := h.finish("nobody"); test.Outcome != model.TestPassed || outcomes(test)["skipped"] != n["skipped"] {
		t.Errorf("test %+v", test)
	}
}

// Nobody is in front of the screen, but the test wasn't told.
func TestReceiverTestGivesUpAsking(t *testing.T) {
	h := newTestedHome(t, 23)
	h.app.tests.Patience = 300 * time.Millisecond
	h.begin(`{}`)
	asked := 0
	for q := h.question(""); q != nil; q = h.question(q.ID) {
		asked++
	}
	if test := h.test(); asked != 2 || test.Outcome != model.TestPassed {
		t.Errorf("%d questions, test %+v", asked, test)
	}
}

func TestReceiverTestStopped(t *testing.T) {
	h := newTestedHome(t, 24)
	h.play()
	a := look(h.a)
	h.begin(`{}`)
	if h.question("") == nil {
		t.Fatal("no question")
	}
	call(t, http.StatusNoContent, "DELETE", h.base+"/api/v1/receiver-test", nil, nil)
	if test := h.test(); test.Question != nil || test.State != model.TestRestoring && test.State != model.TestDone {
		t.Errorf("after the stop: %+v", test)
	}
	if test := h.finish("yes"); test.Outcome != model.TestStopped || test.Report == "" {
		t.Errorf("test %+v", test)
	}
	h.wantSame("receiver a", a, look(h.a))
	h.resume()
	call(t, http.StatusNoContent, "DELETE", h.base+"/api/v1/receiver-test", nil, nil) // It does nothing.
}

// The program ends during a test, but first restores the receivers.
func TestReceiverTestAtTheEnd(t *testing.T) {
	h := newTestedHome(t, 25)
	h.play()
	a := look(h.a)
	h.begin(`{}`)
	if h.question("") == nil {
		t.Fatal("no question")
	}
	began := time.Now()
	h.stop()
	if d := time.Since(began); d > 9*time.Second {
		t.Errorf("it took %v, and Docker waits only for 10 seconds", d)
	}
	h.wantSame("receiver a", a, look(h.a))
	h.start(t)
	if test := h.test(); test.State != model.TestIdle || test.Results == nil || test.Receivers == nil {
		t.Errorf("after the restart: %+v", test)
	}
	if s := h.state(); len(s.Notices) > 0 {
		t.Errorf("notices %+v", s.Notices)
	}
	h.resume()
}

func TestReceiverVanishesDuringATest(t *testing.T) {
	h := newTestedHome(t, 26)
	h.b.SetPowerByRemote("main", true)
	h.b.SetInputByRemote("main", "hdmi1")
	h.b.SetVolumeByRemote("main", 88)
	call(t, http.StatusOK, "PATCH", h.base+"/api/v1/zones/"+h.zone(h.a, "main"), []byte(`{"maxVolume":10}`), nil)
	a, b, volume := look(h.a), look(h.b), h.a.State().Zone("main").Volume
	h.a.ForgetCalls()
	h.begin(`{}`)
	q := h.question("")
	if q == nil {
		t.Fatal("no question")
	}
	for q != nil && !strings.Contains(q.Text, "RX-S602") { // Now the second one plays.
		h.answer(q.ID, "yes")
		q = h.question(q.ID)
	}
	if q == nil {
		t.Fatal("no question about the second receiver")
	}
	h.b.SetOffline(true)
	h.answer(q.ID, "yes")
	test := h.finish("yes")
	if test.State != model.TestDone || test.Outcome != model.TestProblems {
		t.Errorf("test %+v", test)
	}
	h.wantSame("receiver a", a, look(h.a))
	for _, c := range h.a.CallsTo("main/setVolume") {
		if v, _ := strconv.Atoi(c.Query.Get("volume")); v > 16 && v != volume {
			t.Errorf("raw volume %d is above the zone's maximum", v)
		}
	}
	if maps.Equal(b, look(h.b)) {
		t.Fatal("the test left nothing behind")
	}

	// Yamusi restores it later, and lets the others alone.
	h.post("play", map[string]any{"zoneIds": []string{h.zone(h.a, "main")}, "item": h.album})
	h.wait("the album plays", func(s model.State) bool { return len(s.Streams) == 1 && s.Streams[0].State == model.StatePlaying })
	h.b.SetOffline(false)
	h.eventually("receiver b is as before", func() bool { return maps.Equal(b, look(h.b)) })
	s := h.wait("the state is up to date", func(s model.State) bool { return zoneOf(s, h.zone(h.b, "main")).Input == "hdmi1" })
	if len(s.Notices) > 0 || !s.Streams[0].Owned || s.Test != nil {
		t.Errorf("notices %+v, streams %+v", s.Notices, s.Streams)
	}
	// Yamusi notes that only after it has looked at the receiver once more.
	h.eventually("nothing is left to restore", func() bool { return !strings.Contains(h.left(), h.b.DeviceID()) })
}

var beforeTest = store.Setting[json.RawMessage]{Key: "receivertest.before"}

// left is what the database says about receivers to restore.
func (h *testedHome) left() string {
	h.t.Helper()
	left, err := beforeTest.Get(h.t.Context(), h.app.store)
	if err != nil {
		h.t.Fatal(err)
	}
	return string(left)
}

// kill ends the program in the middle of a test, as far as the receivers and the database can tell.
func (h *testedHome) kill() {
	h.t.Helper()
	left := h.left()
	type state struct {
		power  bool
		input  string
		volume int
	}
	was := map[*sim.Receiver]state{}
	for _, r := range []*sim.Receiver{h.a, h.b} {
		z := r.State().Zone("main")
		was[r] = state{z.On, z.Input, z.Volume}
	}
	h.stop()
	for r, z := range was {
		r.SetPowerByRemote("main", true)
		r.SetInputByRemote("main", z.input)
		r.SetVolumeByRemote("main", z.volume)
		r.SetPowerByRemote("main", z.power)
	}
	h.setLeft(left)
}

// setLeft changes what left returns, while the program doesn't run.
func (h *testedHome) setLeft(left string) {
	h.t.Helper()
	db, err := store.Open(h.t.Context(), filepath.Join(h.cfg.DataDir, store.FileName))
	if err != nil {
		h.t.Fatal(err)
	}
	if err := errors.Join(beforeTest.Set(h.t.Context(), db, json.RawMessage(left)), db.Close()); err != nil {
		h.t.Fatal(err)
	}
}

func (h *testedHome) eventually(what string, ok func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatalf("it never happened: %s", what)
		}
	}
}

// One receiver is unplugged when the program starts again. Music and alarms must not begin only to be stopped.
func TestReceiverTestWasKilledAndAReceiverIsAway(t *testing.T) {
	h := newTestedHome(t, 29)
	for _, r := range []*sim.Receiver{h.a, h.b} {
		r.SetPowerByRemote("main", true)
		r.SetInputByRemote("main", "hdmi1")
		r.SetVolumeByRemote("main", 88)
	}
	a, b := look(h.a), look(h.b)
	h.begin(`{}`)
	for q := h.question(""); q != nil && !strings.Contains(q.Text, "RX-S602"); q = h.question(q.ID) {
		h.answer(q.ID, "yes")
	}
	h.kill()
	if maps.Equal(a, look(h.a)) || maps.Equal(b, look(h.b)) {
		t.Fatalf("the test left nothing behind: %v, %v", look(h.a), look(h.b))
	}
	h.b.SetOffline(true)
	began := time.Now()
	h.startAlone(t)
	play := fmt.Sprintf(`{"zoneIds":[%q],"item":{"kind":"album","id":%q}}`, h.zone(h.a, "main"), h.album.ID)
	call(t, http.StatusLocked, "POST", h.base+"/api/v1/play", []byte(play), nil)
	call(t, http.StatusLocked, "PUT", h.base+"/api/v1/zones/"+h.zone(h.a, "main")+"/volume", []byte(`{"volume":20}`), nil)
	call(t, http.StatusLocked, "PUT", h.base+"/api/v1/zones/"+h.zone(h.a, "main")+"/power", []byte(`{"on":false}`), nil)
	if s := h.state(); s.Test == nil || s.Test.State != model.TestRestoring {
		t.Errorf("test %+v", s.Test)
	}
	h.wait("the test is over", func(s model.State) bool { return s.Test == nil })
	if d := time.Since(began); d > 15*time.Second {
		t.Errorf("it took %v", d)
	}
	h.wantSame("receiver a", a, look(h.a))
	call(t, http.StatusOK, "POST", h.base+"/api/v1/play", []byte(play), nil)
	h.wait("the album plays", func(s model.State) bool { return len(s.Streams) == 1 && s.Streams[0].State == model.StatePlaying })

	// A restart in between changes nothing.
	h.stop()
	h.startAlone(t)
	h.wait("the album goes on", func(s model.State) bool {
		return s.Test == nil && len(s.Streams) == 1 && s.Streams[0].State == model.StatePlaying
	})
	h.b.SetOffline(false)
	h.eventually("receiver b is as before", func() bool { return maps.Equal(b, look(h.b)) })
	h.eventually("nothing is left", func() bool { return !strings.Contains(h.left(), h.b.DeviceID()) })
	if s := h.state(); len(s.Notices) > 0 || !s.Streams[0].Owned {
		t.Errorf("notices %+v, streams %+v", s.Notices, s.Streams)
	}
}

// Somebody uses the receiver before yamusi can restore it.
func TestReceiverIsUsedAfterATest(t *testing.T) {
	h := newTestedHome(t, 30)
	h.begin(`{}`)
	if h.question("") == nil {
		t.Fatal("no question")
	}
	h.a.SetOffline(true)
	h.b.SetOffline(true)
	call(t, http.StatusNoContent, "DELETE", h.base+"/api/v1/receiver-test", nil, nil)
	h.finish("yes")
	h.a.SetInputByRemote("main", "hdmi3")
	h.a.SetVolumeByRemote("main", 70)
	was := look(h.a)
	h.a.SetOffline(false)
	s := h.wait("people hear of it", func(s model.State) bool { return len(s.Notices) > 0 })
	if text := s.Notices[0].Text; !strings.HasSuffix(text, " isn't as before the receiver test. Check its power, inputs, and volume.") {
		t.Errorf("notice %q", text)
	}
	h.wantSame("receiver a", was, look(h.a))
}

// watchTV lets Main of both receivers hear the TV at the first one. tv reports whether they still do.
func (h *testedHome) watchTV() (tv func() bool) {
	h.t.Helper()
	h.a.SetPowerByRemote("main", true)
	aMain, bMain := h.zone(h.a, "main"), h.zone(h.b, "main")
	h.wait("Main is on", func(s model.State) bool { return zoneOf(s, aMain).Power })
	content := fmt.Sprintf(`{"zoneIds":[%q,%q],"receiverId":%q,"input":"hdmi2"}`, aMain, bMain, h.a.DeviceID())
	call(h.t, http.StatusOK, "PUT", h.base+"/api/v1/zones/input", []byte(content), nil)
	tv = func() bool {
		return h.a.State().Zone("main").Hears == "input:hdmi2" && h.b.State().Zone("main").Hears == "input:hdmi2"
	}
	h.eventually("both hear the TV", tv)
	h.wait("yamusi sees the link", func(model.State) bool { return len(h.app.tests.House.LinkedZones()) == 1 })
	return tv
}

// A receiver drops out, and is back when yamusi links it again. It must be restored first, because yamusi uses it after that.
func TestReceiverTestRestoresBeforeItLinks(t *testing.T) {
	h := newTestedHome(t, 33)
	tv := h.watchTV()
	h.b.SetVolumeByRemote("main", 88)
	h.app.tests.OnChange = func() {
		for _, r := range h.app.tests.Now().Results {
			if r.Test == check.StepRestore && r.Outcome == "failed" {
				h.b.SetOffline(false)
			}
		}
	}
	h.begin(`{}`)
	q := h.question("")
	for q != nil && !strings.Contains(q.Text, "RX-S602") {
		h.answer(q.ID, "yes")
		q = h.question(q.ID)
	}
	if q == nil {
		t.Fatal("no question about the second receiver")
	}
	h.b.SetOffline(true)
	call(t, http.StatusNoContent, "DELETE", h.base+"/api/v1/receiver-test", nil, nil)
	h.finish("yes")
	h.eventually("both hear the TV again", tv)
	h.eventually("nothing is left", func() bool {
		left := h.left()
		return !strings.Contains(left, "hdmi2") && !strings.Contains(left, h.b.DeviceID())
	})
	if v := h.b.State().Zone("main").Volume; v != 88 {
		t.Errorf("volume %d", v)
	}
	if s := h.state(); len(s.Notices) > 0 {
		t.Errorf("notices %+v", s.Notices)
	}
}

// killWhileLate ends the program in the middle of a test, after which r was late already.
func (h *testedHome) killWhileLate(r *sim.Receiver) {
	h.t.Helper()
	left := h.left()
	h.kill()
	var saved struct {
		At              time.Time
		Receivers, Late []map[string]any
		Links           json.RawMessage
	}
	if err := json.Unmarshal([]byte(left), &saved); err != nil {
		h.t.Fatal(err)
	}
	saved.Receivers = slices.DeleteFunc(saved.Receivers, func(b map[string]any) bool {
		if b["ID"] != r.DeviceID() {
			return false
		}
		b["At"] = saved.At
		saved.Late = append(saved.Late, b)
		return true
	})
	content, err := json.Marshal(saved)
	if err != nil || len(saved.Late) != 1 {
		h.t.Fatalf("late %v, %v", saved.Late, err)
	}
	h.setLeft(string(content))
}

// The program was killed during a test, and a receiver was late already. That one is restored before the links, too.
func TestReceiverTestRestoresLateOnesBeforeItLinks(t *testing.T) {
	h := newTestedHome(t, 34)
	tv := h.watchTV()
	h.b.SetVolumeByRemote("main", 88)
	h.begin(`{}`)
	for q := h.question(""); q != nil && !strings.Contains(q.Text, "RX-S602"); q = h.question(q.ID) {
		h.answer(q.ID, "yes")
	}
	h.killWhileLate(h.b)
	h.startAlone(t)
	h.eventually("both hear the TV again", tv)
	h.eventually("nothing is left", func() bool {
		left := h.left()
		return !strings.Contains(left, "hdmi2") && !strings.Contains(left, h.b.DeviceID())
	})
	if v := h.b.State().Zone("main").Volume; v != 88 {
		t.Errorf("volume %d", v)
	}
	if s := h.state(); len(s.Notices) > 0 {
		t.Errorf("notices %+v", s.Notices)
	}
}

// Restoring a late receiver takes a while. A zone that somebody uses meanwhile isn't linked again.
func TestReceiverTestLinksNothingThatChangedMeanwhile(t *testing.T) {
	h := newTestedHome(t, 36)
	h.watchTV()
	h.a.SetVolumeByRemote("main", 88)
	h.begin(`{}`)
	h.question("")
	h.killWhileLate(h.a)
	if v := h.a.State().Zone("main").Volume; v == 88 {
		t.Fatal("the test hasn't changed the volume yet")
	}
	h.a.ChangeQuirks(func(q *sim.Quirks) { q.Delay = 100 * time.Millisecond })
	h.startAlone(t)
	h.eventually("receiver a is almost restored", func() bool { return h.a.State().Zone("main").Volume == 88 })
	h.b.SetPowerByRemote("main", true)
	h.b.SetInputByRemote("main", "hdmi1")
	h.eventually("nothing is left", func() bool {
		left := h.left()
		return !strings.Contains(left, "hdmi2") && !strings.Contains(left, h.a.DeviceID())
	})
	if hears := h.b.State().Zone("main").Hears; hears != "input:hdmi1" {
		t.Errorf("receiver b plays %q", hears)
	}
	if s := h.state(); len(s.Notices) > 0 {
		t.Errorf("notices %+v", s.Notices)
	}
}

// The program was killed during a test, and then the music can't be stopped. The receivers still come before the links.
func TestReceiverTestRestoresBeforeItLinksWithoutSuspend(t *testing.T) {
	h := newTestedHome(t, 35)
	tv := h.watchTV()
	h.b.SetVolumeByRemote("main", 88)
	h.begin(`{}`)
	for q := h.question(""); q != nil && !strings.Contains(q.Text, "RX-S602"); q = h.question(q.ID) {
		h.answer(q.ID, "yes")
	}
	h.kill()
	db, err := sql.Open("sqlite", filepath.Join(h.cfg.DataDir, store.FileName))
	if err != nil {
		t.Fatal(err)
	}
	// Nothing can be noted while receivers are left, so Suspend fails.
	_, err = db.ExecContext(t.Context(), `CREATE TRIGGER full BEFORE UPDATE ON settings
		WHEN new.key = 'receivertest.before' AND json_array_length(new.value, '$.Receivers') > 0
		BEGIN SELECT RAISE(ABORT, 'the disk is full'); END`)
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	h.startAlone(t)
	h.eventually("both hear the TV again", tv)
	h.eventually("nothing is left", func() bool {
		left := h.left()
		return !strings.Contains(left, "hdmi2") && !strings.Contains(left, h.b.DeviceID())
	})
	if v := h.b.State().Zone("main").Volume; v != 88 {
		t.Errorf("volume %d", v)
	}
	if s := h.state(); len(s.Notices) > 0 {
		t.Errorf("notices %+v", s.Notices)
	}
}

// Zones that heard the TV through a link hear it again, also if the program ends during the test.
func TestReceiverTestLinksAgainAfterARestart(t *testing.T) {
	h := newTestedHome(t, 31)
	tv := h.watchTV()
	h.begin(`{}`)
	if h.question("") == nil {
		t.Fatal("no question")
	}
	h.stop()
	if tv() {
		t.Error("the link is still there")
	}
	h.start(t)
	h.eventually("both hear the TV again", tv)
	h.eventually("nothing is left", func() bool { return !strings.Contains(h.left(), "hdmi2") })
	if s := h.state(); len(s.Notices) > 0 {
		t.Errorf("notices %+v", s.Notices)
	}
}

// The receivers lost their power, but yamusi hasn't noticed yet.
func TestReceiverTestOfNothing(t *testing.T) {
	h := newTestedHome(t, 32)
	for _, r := range []*sim.Receiver{h.a, h.b} {
		call(t, http.StatusOK, "PATCH", h.base+"/api/v1/receivers/"+r.DeviceID(), []byte(`{"name":"Dana box"}`), nil)
	}
	h.a.SetOffline(true)
	h.b.SetOffline(true)
	h.begin(`{"unattended":true}`)
	test := h.finish("yes")
	if test.Outcome != model.TestProblems || outcomes(test)["skipped"] != 3 || outcomes(test)["failed"] > 0 {
		t.Errorf("test %+v", test)
	}
	if n := test.Receivers; n[0].Name == n[1].Name || test.Results[0].Receiver != n[0].Name || !strings.HasPrefix(n[0].Name, "Dana box (RX-") {
		t.Errorf("receivers %+v, results %+v", n, test.Results)
	}
}

// The program was killed during a test.
func TestReceiverTestWasCutOff(t *testing.T) {
	h := newTestedHome(t, 27)
	saved := func(at time.Time) string {
		zones := map[string]any{}
		for _, z := range h.a.State().Zones {
			zones[z.ID] = map[string]any{"On": z.On, "Input": z.Input, "Volume": z.Volume, "Mute": z.Mute}
			if z.MaxVolume == 0 { // It has only HDMI.
				zones[z.ID] = map[string]any{"On": z.On, "Input": z.Input}
			}
		}
		zones["main"] = map[string]any{"On": true, "Input": "hdmi1", "Volume": 40, "Mute": true}
		content, err := json.Marshal(map[string]any{"At": at, "Receivers": []any{map[string]any{"ID": h.a.DeviceID(), "Zones": zones}}})
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	restart := func(at time.Time) {
		t.Helper()
		if err := beforeTest.Set(t.Context(), h.app.store, json.RawMessage(saved(at))); err != nil {
			t.Fatal(err)
		}
		h.stop()
		h.start(t)
	}
	restart(time.Now().Add(-2 * time.Hour))
	h.wait("people hear of it", func(s model.State) bool { return s.Test == nil && len(s.Notices) == 1 })
	call(t, http.StatusNoContent, "DELETE", h.base+"/api/v1/notices", nil, nil)
	if h.a.State().Zone("main").On {
		t.Error("an old test turned a zone on")
	}
	restart(time.Now())
	h.wait("the receiver is as before", func(s model.State) bool { return s.Test == nil && zoneOf(s, h.zone(h.a, "main")).Power })
	if z := h.a.State().Zone("main"); z.Input != "hdmi1" || z.Volume != 40 || !z.Mute {
		t.Errorf("zone %+v", z)
	}
	if s := h.state(); len(s.Notices) > 0 {
		t.Errorf("notices %+v", s.Notices)
	}
	if left := h.left(); strings.Contains(left, h.a.DeviceID()) {
		t.Errorf("left %s", left)
	}
}

func TestReceiverTestRefusals(t *testing.T) {
	h := newTestedHome(t, 28)
	refused := func(want string) {
		t.Helper()
		var problem struct{ Detail string }
		call(t, http.StatusUnprocessableEntity, "POST", h.base+"/api/v1/receiver-test", []byte(`{}`), &problem)
		if problem.Detail != want {
			t.Errorf("got %q, want %q", problem.Detail, want)
		}
	}
	release, err := h.app.tests.Block()
	if err != nil {
		t.Fatal(err)
	}
	refused("A restore is running. Try again when it ends.")
	release()
	h.a.SetOffline(true)
	h.b.SetOffline(true)
	h.wait("both are away", func(s model.State) bool { return !s.Receivers[0].Online && !s.Receivers[1].Online })
	refused("No receivers are online. Check their power and network.")

	// Somebody stops it before it begins.
	h.a.SetOffline(false)
	h.wait("one is back", func(s model.State) bool { return s.Receivers[0].Online || s.Receivers[1].Online })
	services := h.app.tests.Options
	resume, err := services.Schedules.Pause(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	start := func() {
		call(t, http.StatusOK, "POST", h.base+"/api/v1/receiver-test", []byte(`{"unattended":true}`), nil)
	}
	start()
	call(t, http.StatusNoContent, "DELETE", h.base+"/api/v1/receiver-test", nil, nil)
	if test := h.finish("yes"); test.Outcome != model.TestStopped || len(test.Results) > 0 {
		t.Errorf("stopped early: %+v", test)
	}
	resume()

	// A step of the preparation fails. Then everything goes on, so the next test works.
	if err := services.Player.Suspend(t.Context(), false, nil); err != nil {
		t.Fatal(err)
	}
	start()
	if test := h.finish("yes"); test.Outcome != model.TestFailed || test.Problem != "Yamusi had a problem. Check the server log." {
		t.Errorf("failed early: %+v", test)
	}
	services.Player.Continue()

	// The other way round, too.
	start()
	if _, err := h.app.tests.Block(); err != house.ErrTesting { //nolint:errorlint // Exactly this one.
		t.Errorf("a restore during a test: %v", err)
	}
	call(t, http.StatusLocked, "POST", h.base+"/api/v1/backup/restore", zipOf(t, "settings", "{}", nil), nil)
	h.finish("yes")
}
