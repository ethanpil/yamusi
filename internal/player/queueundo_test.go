package player

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/sim"
	"github.com/ethanpil/yamusi/internal/store"
)

func TestPutBackKeepsTheCurrentSong(t *testing.T) {
	ids := func(q *queue, tracks ...string) (ids []string) {
		for _, track := range tracks {
			ids = append(ids, q.entries[slices.IndexFunc(q.entries, func(e entry) bool { return e.Track == track })].ID)
		}
		return ids
	}
	for name, c := range map[string]struct {
		change func(q *queue)
		index  int // Where the music is by the time of the undo.
		want   string
	}{
		"removed":                       {func(q *queue) { _ = q.remove(ids(q, "c", "d")) }, 2, "a b c d [e]"},
		"cleared":                       {func(q *queue) { q.clear() }, 0, "a [b] c d e"},
		"moved":                         {func(q *queue) { _ = q.move(ids(q, "e")[0], ids(q, "c")[0]) }, 2, "a b c d [e]"},
		"added":                         {func(q *queue) { q.add([]string{"x", "y"}, true) }, 4, "a b [c] d e"},
		"added, and playing":            {func(q *queue) { q.add([]string{"x", "y"}, true) }, 3, "a b [y] c d e"},
		"added at the end, and playing": {func(q *queue) { q.add([]string{"x", "y"}, false) }, 5, "a b c d e [x]"},
	} {
		t.Run(name, func(t *testing.T) {
			q := newQueue(strings.Fields("a b c d e"), 1, false)
			old := q.clone()
			c.change(q)
			q.index = c.index
			q.putBack(old.entries)
			got := strings.Replace(" "+q.tracks()+" ", " "+q.current().Track+" ", " ["+q.current().Track+"] ", 1)
			if strings.TrimSpace(got) != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// Whatever people undo, the current song stays, and turning shuffle off gives the original order.
func TestRandomPutBack(t *testing.T) {
	for range 500 {
		q := newQueue(strings.Fields("a b c d e f"), rand.IntN(6), rand.IntN(2) == 0)
		var olds []*queue
		for range 5 {
			olds = append(olds, q.clone())
			some := func() string { return q.entries[rand.IntN(len(q.entries))].ID }
			switch rand.IntN(4) {
			case 0:
				q.add([]string{"n", "m"}, rand.IntN(2) == 0)
			case 1:
				must(t, q.move(some(), some()))
			case 2:
				_ = q.remove([]string{some()})
			case 3:
				if rand.IntN(3) == 0 {
					q.clear()
				}
			}
			q.index = rand.IntN(len(q.entries))
		}
		for _, old := range slices.Backward(olds) {
			now, version := q.current().ID, q.version
			q.putBack(slices.Clone(old.entries))
			if q.current().ID != now || q.version <= version {
				t.Fatal("the current song or the version is wrong")
			}
			rest := slices.DeleteFunc(slices.Clone(q.entries), func(e entry) bool { _, there := old.find(e.ID); return !there })
			if len(rest) != len(old.entries) || len(q.entries) > len(rest)+1 {
				t.Fatalf("got %q, want %q", q.tracks(), old.tracks())
			}
			orders := map[int]bool{}
			for i, e := range q.entries {
				orders[e.Order] = true
				if !q.shuffle && i > 0 && e.Order <= q.entries[i-1].Order {
					t.Fatalf("not in order: %+v", q.entries)
				}
			}
			if len(orders) != len(q.entries) {
				t.Fatalf("repeats in %+v", q.entries)
			}
		}
		if q.shuffle {
			q.setShuffle(false)
			kept := slices.DeleteFunc(slices.Clone(q.entries), func(e entry) bool { return e.Track > "f" })
			if got := (&queue{entries: kept}).tracks(); got != "a b c d e f" {
				t.Fatalf("without shuffle: %q", got)
			}
		}
	}
}

func (l *lab) queue(id string) string {
	l.t.Helper()
	page, _, err := l.Queue(l.t.Context(), id, storeAll)
	must(l.t, err)
	var titles []string
	for _, item := range page.Items {
		titles = append(titles, item.Track.Title)
	}
	return strings.Join(titles, " ")
}

func (l *lab) wantQueue(id, want string) {
	l.t.Helper()
	if got := l.queue(id); got != want {
		l.t.Errorf("the queue is %q, want %q", got, want)
	}
}

func (l *lab) entries(id string) []string {
	l.t.Helper()
	page, _, err := l.Queue(l.t.Context(), id, storeAll)
	must(l.t, err)
	var ids []string
	for _, item := range page.Items {
		ids = append(ids, item.ID)
	}
	return ids
}

func TestUndoQueueChanges(t *testing.T) {
	l := newLab(t, labOptions{speed: 1, songs: []float64{100, 100, 100, 100}}, sim.RXA6A)
	id := l.play("one", "a.main").StreamID
	l.wantState(id, model.StatePlaying, "one")
	starts := len(l.sims["a"].CallsTo("AVTransport/Play"))
	e, ids := l.edit(id), l.entries(id)
	edited := func(out *Outcome, err error) string {
		t.Helper()
		must(t, err)
		if out.UndoID == "" || out.StreamID != id {
			t.Fatalf("outcome: %+v", out)
		}
		return out.UndoID
	}
	undo := func(undoID string) error {
		t.Helper()
		out, err := l.Undo(t.Context(), undoID)
		if err == nil && out.StreamID != id {
			t.Errorf("outcome: %+v", out)
		}
		return err
	}
	add := func(mode string) *Outcome {
		t.Helper()
		out, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "track", ID: l.songs["four"]}, Mode: mode})
		must(t, err)
		if !out.Added {
			t.Errorf("outcome: %+v", out)
		}
		return out
	}

	removed := edited(l.Remove(e, ids[1:2]))
	moved := edited(l.Move(e, ids[3], ids[2]))
	next := edited(add(ModeNext), nil)
	last := edited(add(ModeEnd), nil)
	cleared := edited(l.Clear(e))
	l.wantQueue(id, "one")
	if out, err := l.Clear(e); err != nil || out.UndoID != "" {
		t.Errorf("nothing was cleared, but got %+v, %v", out, err)
	}
	if err := undo(last); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("undid an older change first: %v", err)
	}
	for _, step := range []struct{ undo, want string }{
		{cleared, "one four four three four"}, {last, "one four four three"}, {next, "one four three"},
		{moved, "one three four"}, {removed, "one two three four"},
	} {
		must(t, undo(step.undo))
		l.wantQueue(id, step.want)
	}
	if err := undo(removed); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("undid it twice: %v", err)
	}

	// Skips are no change, but shuffle is one.
	removed = edited(l.Remove(e, ids[1:2]))
	l.control(CommandNext, "a.main")
	l.wantState(id, model.StatePlaying, "three")
	must(t, undo(removed))
	l.wantQueue(id, "one two three four")
	if s := l.stream(id); s.Now.Title != "three" || s.Queue.Index != 2 || s.State != model.StatePlaying {
		t.Errorf("after the undo: %+v", s)
	}
	if n := len(l.sims["a"].CallsTo("AVTransport/Play")); n != starts+1 {
		t.Errorf("%d starts, want %d", n, starts+1)
	}
	removed = edited(l.Remove(e, ids[1:2]))
	must(t, l.SetShuffle(e, true))
	if err := undo(removed); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("undid it after shuffle: %v", err)
	}
	if s := l.stream(id); s.Queue.Length != 3 || !s.Queue.Shuffle {
		t.Errorf("the queue changed: %+v", s.Queue)
	}
}

// The receiver holds the next song already when an undo puts another one there.
func TestUndoReplacesTheNextSong(t *testing.T) {
	l := newLab(t, labOptions{songs: []float64{60, 40, 40}}, sim.RXA6A)
	id := l.play("one", "a.main").StreamID
	l.wantState(id, model.StatePlaying, "one")
	out, err := l.Remove(l.edit(id), l.entries(id)[1:2])
	must(t, err)
	l.eventually("the receiver has the next song", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		s := l.find(id)
		return s.next != nil && s.ready == nil
	})
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	for _, song := range []string{"two", "three"} {
		l.wantHears(song, "a.main")
	}
}

func TestUndoneEditIsNoChoice(t *testing.T) {
	l := newLab(t, labOptions{speed: 1}, sim.RXA6A)
	id, zone := l.play("one", "a.main").StreamID, l.id("a.main")
	chosen := func() any {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.chosen[zone]
	}
	clearAll := func() *Outcome {
		out, err := l.Clear(Edit{StreamID: id, ZoneIDs: l.ids("a.main")})
		must(t, err)
		return out
	}
	before := chosen()
	out := clearAll()
	if chosen() == before {
		t.Error("the change was no choice")
	}
	_, err := l.Undo(t.Context(), out.UndoID)
	must(t, err)
	if chosen() != before {
		t.Error("the undone change is still a choice")
	}
	out = clearAll()
	l.control(CommandPause, "a.main")
	paused := chosen()
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	if chosen() != paused {
		t.Error("the undo forgot the pause")
	}
}

func TestUndosOfLongQueuesStayBounded(t *testing.T) {
	p := &Player{now: time.Now, pace: normalPace}
	s := &stream{id: "s", queue: newQueue(make([]string, maxKept/3), 0, false)}
	p.streams = []*stream{s}
	for range 10 {
		c := p.beforeEdit()
		c.note(s)
		s.queue.add([]string{"x"}, true)
		if p.rememberEdit(c) == "" {
			t.Fatal("nothing to undo")
		}
	}
	if len(p.undos) != 2 {
		t.Errorf("%d undos are left", len(p.undos))
	}
}

func TestTimeLeft(t *testing.T) {
	l := newLab(t, labOptions{speed: 1, songs: []float64{100, 110, 120, 130}}, sim.RXA6A)
	id := l.play("one", "a.main").StreamID
	want := func(seconds float64) {
		t.Helper()
		l.eventually("the time left is right", func() bool {
			rest := l.stream(id).Queue.RestDuration
			return rest != nil && *rest == seconds
		})
	}
	// at once is for changes after which the number must never be missing.
	atOnce := func(seconds float64) {
		t.Helper()
		if rest := l.stream(id).Queue.RestDuration; rest == nil || *rest != seconds {
			t.Errorf("got %v, want %v", rest, seconds)
		}
	}
	want(360)
	l.control(CommandNext, "a.main")
	atOnce(250)
	_, err := l.Play(t.Context(), PlayRequest{ZoneIDs: l.ids("a.main"), Item: model.PlayItem{Kind: "track", ID: l.songs["one"]}, Mode: ModeEnd})
	must(t, err)
	atOnce(350)
	out, err := l.Clear(l.edit(id))
	must(t, err)
	atOnce(0)
	must(t, l.store.SetTracksMissing(t.Context(), []string{l.songs["three"]}, true))
	l.LibraryChanged()
	_, err = l.Undo(t.Context(), out.UndoID)
	must(t, err)
	want(230)
}

// The web app counts its moves with the version, to know which of them the server has. One that jumps shows rows at
// their old place while a second move is on its way.
func TestVersionCountsChanges(t *testing.T) {
	q := newQueue(strings.Fields("a b c d"), 0, false)
	time.Sleep(5 * time.Millisecond) // It begins with the time.
	version := q.version
	must(t, q.move(q.entries[1].ID, ""))
	if q.version != version+1 {
		t.Errorf("one move went from %d to %d", version, q.version)
	}
}

// An undo can bring back a copy from before other changes.
func TestCopiesOfAQueueNeverShareAVersion(t *testing.T) {
	q := newQueue(strings.Fields("a b c d"), 0, false)
	old := q.clone()
	must(t, q.move(q.entries[1].ID, ""))
	old.clear()
	if old.version == q.version {
		t.Error("different songs have the same version")
	}
	loaded := unpackState("s", savedState{Version: 7}, q.entries, time.Now()).queue
	loaded.clear()
	if loaded.version != 9 {
		t.Errorf("version after a restart and a change: %d", loaded.version)
	}
}
