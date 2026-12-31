package player

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

func (q *queue) tracks() string {
	var ids []string
	for _, e := range q.entries {
		ids = append(ids, e.Track)
	}
	return strings.Join(ids, " ")
}

func TestQueueEdits(t *testing.T) {
	q := newQueue([]string{"a", "b", "c", "d"}, 1, false)
	want := func(tracks, current string) {
		t.Helper()
		if q.tracks() != tracks || q.current().Track != current {
			t.Errorf("queue %q at %q, want %q at %q", q.tracks(), q.current().Track, tracks, current)
		}
	}
	id := func(track string) string {
		return q.entries[slices.IndexFunc(q.entries, func(e entry) bool { return e.Track == track })].ID
	}
	must(t, q.move(id("d"), id("a")))
	want("d a b c", "b")
	must(t, q.move(id("b"), ""))
	want("d a c b", "b")
	must(t, q.move(id("b"), id("a")))
	want("d b a c", "b")
	q.add([]string{"x", "y"}, true)
	want("d b x y a c", "b")
	q.add([]string{"z"}, false)
	want("d b x y a c z", "b")
	must(t, q.remove([]string{id("d"), id("y")}))
	want("b x a c z", "b")
	version := q.version
	if err := q.remove([]string{id("b")}); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("removed the current song: %v", err)
	}
	if err := q.remove([]string{"?"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("got %v", err)
	}
	if err := q.move(id("a"), "?"); !errors.Is(err, store.ErrNotFound) || q.version != version {
		t.Errorf("got %v", err)
	}
	q.clear()
	want("b", "b")
}

func TestShuffleReturnsToTheOriginalOrder(t *testing.T) {
	var tracks []string
	for i := range 50 {
		tracks = append(tracks, strconv.Itoa(i))
	}
	q := newQueue(tracks, 20, true)
	if q.index != 0 || q.current().Track != "20" || q.tracks() == strings.Join(tracks, " ") {
		t.Fatalf("shuffled to %q at %d", q.tracks(), q.index)
	}
	q.index = 7
	now := q.current().Track
	q.add([]string{"next"}, true)
	q.add([]string{"end"}, false)
	must(t, q.move(q.entries[30].ID, q.entries[2].ID)) // Doesn't change the original order.
	q.setShuffle(false)
	at := slices.Index(tracks, now)
	want := slices.Concat(tracks[:at+1], []string{"next"}, tracks[at+1:], []string{"end"})
	if q.tracks() != strings.Join(want, " ") || q.current().Track != now {
		t.Errorf("back to %q at %q", q.tracks(), q.current().Track)
	}
}

func TestQueueNeighbors(t *testing.T) {
	q := newQueue([]string{"a", "b"}, 1, false)
	for _, c := range []struct {
		repeat                   string
		following, after, before int // -1 for none.
	}{
		{model.RepeatOff, -1, -1, 0},
		{model.RepeatAll, 0, 0, 0},
		{model.RepeatOne, 1, 0, 0},
	} {
		q.repeat = c.repeat
		for name, got := range map[string]func() (int, bool){"following": q.following, "after": q.after, "before": q.before} {
			i, ok := got()
			if !ok {
				i = -1
			}
			if want := map[string]int{"following": c.following, "after": c.after, "before": c.before}[name]; i != want {
				t.Errorf("repeat %s: %s is %d, want %d", c.repeat, name, i, want)
			}
		}
	}
}

// Whatever people do, the current song stays, and IDs and original places stay unique.
func TestRandomQueueEdits(t *testing.T) {
	for range 200 {
		q := newQueue([]string{"a", "b", "c", "d", "e"}, rand.IntN(5), rand.IntN(2) == 0)
		for range 40 {
			now := q.current()
			some := func() string { return q.entries[rand.IntN(len(q.entries))].ID }
			switch rand.IntN(6) {
			case 0:
				q.setShuffle(!q.shuffle)
			case 1:
				q.add([]string{"n", "m"}, true)
			case 2:
				q.add([]string{"z"}, false)
			case 3:
				must(t, q.move(some(), some()))
			case 4:
				_ = q.remove([]string{some()}) // The current one is refused.
			case 5:
				must(t, q.move(some(), ""))
			}
			if q.current().ID != now.ID {
				t.Fatal("the current song changed")
			}
			ids, orders := map[string]bool{}, map[int]bool{}
			for _, e := range q.entries {
				ids[e.ID], orders[e.Order] = true, true
			}
			if len(ids) != len(q.entries) || len(orders) != len(q.entries) {
				t.Fatalf("repeats in %+v", q.entries)
			}
		}
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func errorOf(_ *Outcome, err error) error { return err }
