package player

import (
	"context"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// Describe fills in the streams, resumables, and notices of a state. It also sets StreamID of the zones in Receivers,
// because yamusi's streams have IDs of their own that stay the same when another receiver takes the lead.
func (p *Player) Describe(ctx context.Context, state *model.State) error {
	p.mu.Lock()
	p.expire()
	p.forgetRemoved()
	views := make([]view, len(p.streams))
	for i, s := range p.streams {
		views[i] = p.view(s)
	}
	old := make([]view, len(p.parked))
	for i, s := range p.parked {
		old[i] = p.view(s.stream)
		old[i].reason, old[i].at = s.reason, s.at
	}
	others := p.foreign()
	state.Notices = append([]model.Notice{}, p.notices...)
	p.mu.Unlock()

	var ids []string
	for _, v := range slices.Concat(views, old) {
		if v.track != "" {
			ids = append(ids, v.track)
		}
	}
	tracks, err := p.tracks(ctx, ids)
	if err != nil {
		return err
	}
	state.Streams, state.Resumable = []model.Stream{}, []model.Resumable{}
	hears := map[string]string{}
	for _, v := range views {
		v.describe(tracks)
		state.Streams = append(state.Streams, v.Stream)
		for _, zone := range v.ZoneIDs {
			hears[zone] = v.ID
		}
	}
	for _, o := range others {
		state.Streams = append(state.Streams, o.Stream)
		for _, zone := range o.ZoneIDs {
			hears[zone] = o.ID
		}
	}
	for _, v := range old {
		v.describe(tracks)
		state.Resumable = append(state.Resumable, model.Resumable{
			ID: v.ID, ZoneIDs: v.ZoneIDs, Now: v.Now, At: v.at, Reason: v.reason,
		})
	}
	for i := range state.Receivers {
		for j := range state.Receivers[i].Zones {
			z := &state.Receivers[i].Zones[j]
			z.StreamID = hears[z.ID]
		}
	}
	return nil
}

// Streams lists everything that plays, in yamusi's own streams first.
func (p *Player) Streams(ctx context.Context) ([]model.Stream, error) {
	var state model.State
	err := p.Describe(ctx, &state)
	return state.Streams, err
}

// Resumables lists what gave way to something else, the latest first.
func (p *Player) Resumables(ctx context.Context) ([]model.Resumable, error) {
	var state model.State
	err := p.Describe(ctx, &state)
	return state.Resumable, err
}

// Notices lists what people should know, the latest last.
func (p *Player) Notices() []model.Notice {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire()
	return append([]model.Notice{}, p.notices...)
}

// view is a stream for people. The song is filled in later, without the lock.
type view struct {
	model.Stream
	track  string
	reason string
	at     time.Time
}

// view is called with mu held.
func (p *Player) view(s *stream) view {
	v := view{Stream: model.Stream{
		ID: s.id, ZoneIDs: append([]string{}, p.existing(s.route.ZoneIDs)...), Owned: true, State: s.status,
		Position: s.pos.Seconds(), PositionAt: s.posAt, CanPause: true, Error: s.problem,
	}}
	if s.recovering && s.goal.playing {
		v.State = model.StateLoading // It isn't clear yet whether it still plays.
	}
	if s.queue != nil {
		v.track = s.queue.current().Track
		v.Queue = s.queue.info(s.from)
		_, canSkip := s.queue.after()
		v.CanSkip, v.CanSeek = canSkip || s.queue.index > 0, true
		return v
	}
	v.Now = s.show
	if s.title != "" {
		v.Now.Artist = s.title
	}
	return v
}

func (v *view) describe(tracks map[string]model.Track) {
	if v.track == "" {
		return
	}
	t := tracks[v.track]
	v.Now = model.NowPlaying{
		Kind: "track", Title: t.Title, Artist: t.Artist, Album: t.Album, TrackID: t.ID, AlbumID: t.AlbumID,
		ArtURL: t.ArtURL, Duration: t.Duration,
	}
	v.CanSeek = v.CanSeek && t.Duration > 0
}

// foreign lists what plays without yamusi. mu is held.
func (p *Player) foreign() []house.Source {
	var others []house.Source
	var ours []string
	for _, s := range p.streams {
		ours = union(ours, s.route.ZoneIDs)
	}
	for _, o := range p.house.Sources() {
		if o.Input == yxc.InputServer && p.at(o.ReceiverID) != nil {
			continue
		}
		o.ZoneIDs = without(o.ZoneIDs, ours)
		if p.options.SourceArt != nil {
			o.Stream.Now.ArtURL = p.options.SourceArt(o)
		}
		o.Stream.ZoneIDs = o.ZoneIDs
		if len(o.ZoneIDs) > 0 {
			others = append(others, o)
		}
	}
	return others
}

// expire forgets old notices and resumables. mu is held.
func (p *Player) expire() {
	p.forgetUndos()
	now := p.now()
	p.notices = slices.DeleteFunc(p.notices, func(n model.Notice) bool { return now.Sub(n.At) > noticeAge })
	p.parked = slices.DeleteFunc(p.parked, func(old *parked) bool {
		if now.Sub(old.at) <= parkedAge {
			return false
		}
		p.forget(old)
		return true
	})
}

// existing leaves out the zones of receivers that were removed.
func (p *Player) existing(zones []string) []string {
	return slices.DeleteFunc(slices.Clone(zones), func(id string) bool {
		_, err := p.house.Receiver(receiverOf(id))
		return err != nil
	})
}

// forgetRemoved gives up resumables without any zone left. mu is held.
func (p *Player) forgetRemoved() {
	p.parked = slices.DeleteFunc(p.parked, func(old *parked) bool {
		if len(p.existing(old.route.ZoneIDs)) > 0 {
			return false
		}
		p.forget(old)
		return true
	})
}

// ReceiverRemoved makes streams notice at once that a receiver isn't there anymore.
func (p *Player) ReceiverRemoved(receiverID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.streams {
		if slices.Contains(s.receivers(), receiverID) {
			signal(s.kick)
		}
	}
}

// SetTitle is for media.Options.OnTitle. It notes what a station says it plays.
func (p *Player) SetTitle(f media.Fetch, title string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.streams {
		if f.Tag != "" && s.now.Tag == f.Tag && s.title != title {
			s.title = title
			p.changed()
		}
	}
}

// Fetched is for media.Options.OnFetch. That the receiver fetches something is the earliest sign that it goes on.
func (p *Player) Fetched(f media.Fetch) { p.wake(f.Tag) }

// FetchEnded is for media.Options.OnFetchEnd. A receiver that got nothing twice will never play the song, and a station
// whose stream ended has to be connected again.
func (p *Player) FetchEnded(f media.Fetch, result media.FetchResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if result.Complete || result.Bytes > 0 {
		for _, s := range p.streams {
			if result.Complete && result.Bytes > 0 && s.endless() && f.Tag != "" && s.now.Tag == f.Tag {
				s.brokeOff = true
				signal(s.kick)
			}
			if result.Complete && result.Bytes > 0 && f.Tag != "" && s.now.Tag == f.Tag {
				s.delivered = true
			}
		}
		return
	}
	for _, s := range p.streams {
		if f.Tag == "" || s.now.Tag != f.Tag || s.status != model.StateLoading {
			continue
		}
		s.badFetches++
		if s.badFetches >= 2 && s.done.load != s.goal.load {
			s.change(errUnreadable)
		}
	}
}

func (p *Player) wake(tag string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.streams {
		if tag != "" && (s.now.Tag == tag || s.next != nil && s.next.Tag == tag) {
			signal(s.kick)
		}
	}
}
