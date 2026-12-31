package player

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// savedState is what is kept of a stream for the next start, apart from the songs.
type savedState struct {
	Item model.PlayItem `json:"item"`
	From string         `json:"from,omitempty"`
	// Show describes something live.
	Show    model.NowPlaying `json:"show"`
	Index   int              `json:"index"`
	Shuffle bool             `json:"shuffle"`
	Repeat  string           `json:"repeat"`
	Version int64            `json:"version"`
	Route   house.Route      `json:"route"`
	Playing bool             `json:"playing"`

	Position time.Duration `json:"position"`
	Length   time.Duration `json:"length"`
	Heard    time.Duration `json:"heard"`
	Counted  bool          `json:"counted"`
	// Now, Next, and Sent recognize what a receiver still plays.
	Now  load   `json:"now"`
	Next *load  `json:"next,omitempty"`
	Sent []load `json:"sent,omitempty"`

	// Reason and At belong to resumables.
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
}

var noticeSetting = store.Setting[[]model.Notice]{Key: "player.notices"}

// save notes that a stream changed. withSongs says that its queue did, too. mu is held.
func (p *Player) save(s *stream, withSongs bool) {
	p.unsaved[s.id] = p.unsaved[s.id] || withSongs
	signal(p.saving)
}

// saveChanges writes changes until the player ends. Changes that come fast are merged.
func (p *Player) saveChanges() {
	ticker := time.NewTicker(p.pace.save)
	defer ticker.Stop()
	for {
		select {
		case <-p.base.Done():
			return
		case <-ticker.C:
			p.mu.Lock()
			for _, s := range p.streams {
				if s.status == model.StatePlaying { // Its position moved.
					p.unsaved[s.id] = p.unsaved[s.id] || false
				}
			}
			p.mu.Unlock()
		case <-p.saving:
			if sleep(p.base, p.pace.merge) != nil {
				return
			}
		}
		p.flush()
	}
}

// flush writes what isn't saved yet. Only one goroutine calls it at a time.
func (p *Player) flush() {
	p.mu.Lock()
	unsaved, notices, withNotices := p.unsaved, slices.Clone(p.notices), p.noticesChanged
	p.unsaved, p.noticesChanged = map[string]bool{}, false
	var writes []store.Playback
	for _, id := range slices.Sorted(maps.Keys(unsaved)) {
		writes = append(writes, p.playback(id, unsaved[id]))
	}
	p.mu.Unlock()
	// Also when the program ends.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(p.base), 10*time.Second)
	defer cancel()
	for _, w := range writes {
		var err error
		if w.Kind == "" {
			err = p.store.DeletePlayback(ctx, w.ID)
		} else {
			err = p.store.SavePlayback(ctx, w)
		}
		if err != nil {
			p.log.Warn("couldn't save a queue for the next start", "error", err)
			p.mu.Lock() // The next write tries again.
			p.unsaved[w.ID] = p.unsaved[w.ID] || unsaved[w.ID]
			p.mu.Unlock()
		}
	}
	if withNotices {
		if err := noticeSetting.Set(ctx, p.store, notices); err != nil {
			p.log.Warn("couldn't save the notices", "error", err)
			p.mu.Lock()
			p.noticesChanged = true
			p.mu.Unlock()
		}
	}
}

// saveNow writes what a stream does without waiting for flush, which writes it again soon.
func (p *Player) saveNow(ctx context.Context, s *stream) {
	p.mu.Lock()
	now := p.playback(s.id, true)
	p.mu.Unlock()
	if now.Kind == "" {
		return // It ended.
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := p.store.SavePlayback(ctx, now); err != nil {
		p.log.Warn("couldn't save a queue for the next start", "error", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.save(s, false) // It can have ended or changed meanwhile.
}

// playback describes a stream or resumable for the database. Kind is empty if there is no such one anymore. mu is
// held.
func (p *Player) playback(id string, withSongs bool) store.Playback {
	out := store.Playback{ID: id}
	s, state := p.find(id), savedState{}
	out.Kind = store.PlaybackStream
	if s == nil {
		i := slices.IndexFunc(p.parked, func(old *parked) bool { return old.id == id })
		if i < 0 {
			return store.Playback{ID: id}
		}
		s, out.Kind = p.parked[i].stream, store.PlaybackResumable
		state.Reason, state.At = p.parked[i].reason, p.parked[i].at
	}
	songs := p.describe(s, &state)
	// These types can't fail.
	out.State, _ = json.Marshal(state)
	if withSongs {
		out.Queue, _ = json.Marshal(songs)
	}
	return out
}

// describe fills in what is kept of a stream, and returns its songs. mu is held.
func (p *Player) describe(s *stream, state *savedState) []entry {
	now := p.now()
	state.Item, state.From, state.Show, state.Route, state.Playing = s.item, s.from, s.show, s.route, s.goal.playing
	state.Position, state.Length = s.position(now, p.speed), s.length
	state.Heard, state.Counted = s.heard+s.passed(now, p.speed), s.counted
	state.Now, state.Next, state.Sent = s.now, s.next, s.sent
	songs := []entry{}
	if s.queue != nil {
		state.Index, state.Shuffle, state.Repeat, state.Version = s.queue.index, s.queue.shuffle, s.queue.repeat, s.queue.version
		songs = s.queue.entries
	}
	return songs
}

// load reads what played before the restart.
func (p *Player) load(ctx context.Context) error {
	saved, err := p.store.Playbacks(ctx)
	if err != nil {
		return err
	}
	if p.notices, err = noticeSetting.Get(ctx, p.store); err != nil {
		p.log.Warn("couldn't read the notices", "error", err)
	}
	for _, one := range saved {
		s, state, err := p.unpack(one)
		if err != nil {
			p.log.Warn("a saved queue is damaged", "queue", one.ID, "error", err)
			continue
		}
		if one.Kind == store.PlaybackResumable {
			p.parked = append(p.parked, &parked{stream: s, reason: state.Reason, at: state.At})
			continue
		}
		s.recovering = true
		p.streams = append(p.streams, s)
		s.kick = make(chan struct{}, 1)
		s.ctx, s.end = context.WithCancelCause(p.base)
	}
	slices.SortFunc(p.parked, func(a, b *parked) int { return b.at.Compare(a.at) })
	return p.loadInterruptions(ctx)
}

func (p *Player) unpack(one store.Playback) (*stream, savedState, error) {
	var state savedState
	var songs []entry
	if err := json.Unmarshal(one.State, &state); err != nil {
		return nil, state, err
	}
	if err := json.Unmarshal(one.Queue, &songs); err != nil {
		return nil, state, err
	}
	return unpackState(one.ID, state, songs, one.UpdatedAt), state, nil
}

func unpackState(id string, state savedState, songs []entry, at time.Time) *stream {
	s := &stream{
		id: id, item: state.Item, from: state.From, show: state.Show, route: state.Route,
		goal: point{load: 1, playing: state.Playing}, status: model.StatePaused, pos: state.Position, posAt: at,
		length: state.Length, heard: state.Heard, counted: state.Counted, now: state.Now, next: state.Next, sent: state.Sent,
	}
	if len(songs) > 0 {
		version := state.Version + 1
		s.queue = &queue{
			entries: songs, index: min(max(state.Index, 0), len(songs)-1), shuffle: state.Shuffle, repeat: state.Repeat,
			version: version, newest: &version,
		}
	}
	return s
}

// recover finds out whether the receiver still plays a stream from before the restart. If so, the player takes over
// again. Otherwise people can resume it.
func (p *Player) recover(ctx context.Context, s *stream) {
	begin, why := p.now(), "Yamusi restarted"
	for {
		o, done := p.stillPlays(ctx, s, p.now().Sub(begin))
		if ctx.Err() != nil {
			return
		}
		if done {
			p.mu.Lock()
			defer p.mu.Unlock()
			s.recovering = false
			defer p.turned()
			defer signal(s.kick)
			if o != nil {
				p.takeOver(s, *o)
				p.log.Info("a receiver still plays a stream", "stream", s.id)
				p.goRun(func(context.Context) { p.work(s) }) //nolint:contextcheck // The stream has its own.
				p.changed()
				return
			}
			if r, err := p.house.Receiver(s.route.ReceiverID); err != nil || !r.Online {
				why = p.receiverName(s.route.ReceiverID) + " doesn't answer"
			} else if reason := p.house.Why(s.route.LeaderZoneID, s.route.ReceiverID); reason != "" {
				why = reason
			}
			p.park(s, why)
			return
		}
		if sleep(ctx, p.pace.loading/2) != nil {
			return
		}
	}
}

// stillPlays returns what the receiver plays if it is this stream. done is false while it isn't clear yet.
func (p *Player) stillPlays(ctx context.Context, s *stream, waited time.Duration) (o *house.Observation, done bool) {
	late := waited > p.pace.recover
	p.mu.Lock()
	receiverID, wanted, zones := s.route.ReceiverID, s.goal.playing, slices.Clone(s.route.ZoneIDs)
	p.mu.Unlock()
	receiver, err := p.house.Player(receiverID)
	if err != nil {
		return nil, true
	}
	last := receiver.Last()
	if !last.Online || last.Changing {
		return nil, late
	}
	// Linked receivers must be there, too, to know who hears it.
	for _, zone := range zones {
		if r, err := p.house.Receiver(receiverOf(zone)); err == nil && !r.Online && waited < p.pace.recover/2 {
			return nil, false
		}
	}
	seen, ok := p.look(ctx, receiverID)
	if !ok || seen.URL == "" && seen.Transport == "" {
		return nil, late // The service that knows the address comes later than the rest.
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	switch v := s.judge(seen, p.speed, p.pace); v {
	case plays, loads, wentOn, resumed, asExpected:
		if v == asExpected && wanted {
			return nil, true
		}
		return &seen, true
	case halted, ended:
		if !wanted {
			return &seen, true
		}
		if v == halted && report(seen) == model.StatePaused {
			return &seen, true // Someone pressed pause meanwhile.
		}
	case left:
		// The zones may not have been read yet. That takes only a moment.
		return nil, waited > p.pace.recover/4
	}
	return nil, true
}
