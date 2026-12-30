package player

import (
	"cmp"
	"crypto/rand"
	"fmt"
	mathrand "math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// queue is a list of songs with the current one. It isn't safe for concurrent use.
type queue struct {
	// entries are in the order in which they play. It is never empty.
	entries []entry
	index   int
	shuffle bool
	repeat  string
	// version changes with the entries, and never goes back, not even after a restart.
	version int64
}

type entry struct {
	// ID is unique within the queue, unlike the song.
	ID    string `json:"id"`
	Track string `json:"track"`
	// Order is the entry's place without shuffle.
	Order int `json:"order"`
}

// newQueue starts at an index. With shuffle, that song comes first.
func newQueue(trackIDs []string, index int, shuffle bool) *queue {
	q := &queue{entries: newEntries(trackIDs), index: index, repeat: model.RepeatOff, version: time.Now().UnixMilli()}
	q.renumber()
	if shuffle {
		q.setShuffle(true)
	}
	return q
}

func newEntries(trackIDs []string) []entry {
	entries := make([]entry, len(trackIDs))
	for i, id := range trackIDs {
		entries[i] = entry{ID: newID(), Track: id}
	}
	return entries
}

func newID() string { return strings.ToLower(rand.Text()[:12]) }

func (q *queue) clone() *queue {
	if q == nil {
		return nil
	}
	c := *q
	c.entries = slices.Clone(q.entries)
	return &c
}

func (q *queue) current() entry { return q.entries[q.index] }

func (q *queue) changed() { q.version++ }

// renumber takes the present order as the one without shuffle.
func (q *queue) renumber() {
	for i := range q.entries {
		q.entries[i].Order = i
	}
}

func (q *queue) find(id string) (int, bool) {
	i := slices.IndexFunc(q.entries, func(e entry) bool { return e.ID == id })
	return i, i >= 0
}

// following returns the index of what plays after the current song by itself.
func (q *queue) following() (int, bool) {
	if q.repeat == model.RepeatOne {
		return q.index, true
	}
	return q.after()
}

// after returns the index of the next song, for when somebody skips the current one.
func (q *queue) after() (int, bool) {
	switch {
	case q.index+1 < len(q.entries):
		return q.index + 1, true
	case q.repeat != model.RepeatOff:
		return 0, true
	}
	return 0, false
}

// before returns the index of the previous song.
func (q *queue) before() (int, bool) {
	switch {
	case q.index > 0:
		return q.index - 1, true
	case q.repeat != model.RepeatOff:
		return len(q.entries) - 1, true
	}
	return 0, false
}

// setShuffle mixes everything behind the current song, or goes back to the original order. The current song stays.
func (q *queue) setShuffle(on bool) {
	if q.shuffle == on {
		return
	}
	now := q.current().ID
	q.shuffle = on
	if on {
		q.entries[0], q.entries[q.index] = q.entries[q.index], q.entries[0]
		rest := q.entries[1:]
		mathrand.Shuffle(len(rest), func(i, j int) { rest[i], rest[j] = rest[j], rest[i] })
	} else {
		slices.SortFunc(q.entries, func(a, b entry) int { return cmp.Compare(a.Order, b.Order) })
	}
	q.index, _ = q.find(now)
	q.changed()
}

// add puts songs behind the current one, or at the end.
func (q *queue) add(trackIDs []string, next bool) {
	added := newEntries(trackIDs)
	at, order := len(q.entries), 0
	for _, e := range q.entries {
		order = max(order, e.Order+1)
	}
	if next {
		at, order = q.index+1, q.current().Order+1
		for i := range q.entries {
			if q.entries[i].Order >= order {
				q.entries[i].Order += len(added)
			}
		}
	}
	for i := range added {
		added[i].Order = order + i
	}
	q.entries = slices.Insert(q.entries, at, added...)
	q.changed()
}

// move puts an entry in front of another one, or at the end if before is empty.
func (q *queue) move(id, before string) error {
	from, ok := q.find(id)
	if !ok {
		return gone("find a song to move")
	}
	if id == before {
		return nil
	}
	now, moved := q.current().ID, q.entries[from]
	if before != "" {
		if _, ok := q.find(before); !ok {
			return gone("find a place in the queue")
		}
	}
	q.entries = slices.Delete(q.entries, from, from+1)
	to := len(q.entries)
	if before != "" {
		to, _ = q.find(before)
	}
	q.entries = slices.Insert(q.entries, to, moved)
	q.index, _ = q.find(now)
	if !q.shuffle {
		q.renumber()
	}
	q.changed()
	return nil
}

// remove takes entries off the list. The current one has to stay.
func (q *queue) remove(ids []string) error {
	now := q.current().ID
	if slices.Contains(ids, now) {
		return invalid("skip this song before you remove it")
	}
	unwanted := make(map[string]bool, len(ids)) // Both lists can be long.
	for _, id := range ids {
		unwanted[id] = true
	}
	before := len(q.entries)
	q.entries = slices.DeleteFunc(q.entries, func(e entry) bool { return unwanted[e.ID] })
	if len(q.entries) == before {
		return gone("find songs to remove")
	}
	q.index, _ = q.find(now)
	q.changed()
	return nil
}

// clear leaves only the current song.
func (q *queue) clear() {
	q.entries, q.index = []entry{q.current()}, 0
	q.renumber()
	q.changed()
}

func (q *queue) info(from string) *model.QueueInfo {
	return &model.QueueInfo{
		Length: len(q.entries), Index: q.index, Shuffle: q.shuffle, Repeat: q.repeat, Version: q.version, From: from,
	}
}

// invalid is an error whose text the API shows. It starts in lower case and has no final period.
func invalid(text string) error { return fmt.Errorf("%w: %s", store.ErrInvalid, text) }

func gone(what string) error { return fmt.Errorf("%s: %w", what, store.ErrNotFound) }
