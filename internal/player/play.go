package player

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// Modes of Play.
const (
	// ModeReplace plays now. It is the default.
	ModeReplace = "replace"
	// ModeNext queues behind the current song, and ModeEnd behind the last.
	ModeNext = "next"
	ModeEnd  = "end"
)

// PlayRequest asks to play something in zones.
type PlayRequest struct {
	ZoneIDs []string
	// Off are other zones to turn off, and Volumes the volumes in percent that zones get before the music starts. They
	// are only for ModeReplace. Undo brings both back.
	Off     []string
	Volumes map[string]int
	Item    model.PlayItem
	Mode    string
	// Resolve is the ID of the chosen option of an earlier *model.Conflict, or house.ResolveAuto.
	Resolve string
	// Program is used instead of asking a Resolver for Item. It doesn't survive a restart if it is Live.
	Program *Program
}

// Outcome is what an action did.
type Outcome struct {
	// StreamID is the stream that plays now. It is empty after a stop, and for sources without a queue.
	StreamID string
	// SourceID is what the zones hear if it has no queue, such as an input. It is the ID of a house.Source.
	SourceID string
	// UndoID can be given to Undo for a short time. It is empty if there is nothing to undo.
	UndoID string
	// Added is true if the songs went to queues that play.
	Added bool
	// Failed are zones that didn't do what was asked, while the rest did.
	Failed []house.ZoneProblem
	// Late are zones whose receivers are still linking. They join by themselves.
	Late []string
}

func newOutcome(result *house.Result) *Outcome {
	out := &Outcome{Failed: result.Failed}
	if result.Route != nil {
		out.Late = result.Route.Late
	}
	return out
}

// Play plays an item in the zones, or queues it. It returns when the zones are ready. Whether the music starts shows in
// the stream's State and Error. Replaced music ends, and Undo brings it back.
func (p *Player) Play(ctx context.Context, req PlayRequest) (*Outcome, error) {
	if err := p.available(); err != nil {
		return nil, err
	}
	all := union(req.ZoneIDs, req.Off)
	asked, done := p.arrive(all, req.Resolve)
	defer done()
	program := req.Program
	if program == nil {
		if req.Item.Kind == "announcement" {
			return nil, invalid("choose music to play instead") // See Interrupt.
		}
		var err error
		if program, err = p.resolve(ctx, req.Item); err != nil {
			return nil, err
		}
	}
	if len(program.TrackIDs) > 0 {
		if _, err := program.start(req.Item); err != nil {
			return nil, err
		}
	}
	switch req.Mode {
	case ModeNext, ModeEnd:
		if out, done, err := p.enqueue(ctx, req, program); done || err != nil {
			return out, err
		}
	case "", ModeReplace:
	default:
		return nil, invalid("choose when to play this")
	}
	a, err := p.begin(ctx, all, claim{asked: asked})
	if err != nil {
		return nil, err
	}
	defer a.end()
	before := a.moment(all)
	result, err := p.house.Connect(a.ctx, house.ConnectRequest{ //nolint:contextcheck // a.ctx comes from ctx.
		ZoneIDs: req.ZoneIDs, Off: req.Off, Input: program.Input, ReceiverID: program.ReceiverID, Fresh: program.Then != nil, Resolve: req.Resolve,
	})
	a.settleOrLeave(result, err, chosen(all, req.Resolve))
	if err != nil {
		return nil, err
	}
	out := newOutcome(result)
	volumes := maps.Clone(req.Volumes)
	maps.DeleteFunc(volumes, func(id string, _ int) bool { return !slices.Contains(result.Route.ZoneIDs, id) }) // An answer can leave zones out.
	before.levels = p.setLevels(a.ctx, volumes, out)                                                            //nolint:contextcheck // As above.
	if program.Input != "" && (program.Input != yxc.InputServer || program.Then != nil) {
		if program.Input == yxc.InputServer {
			p.leaveTo(result.Route.ReceiverID)
		}
		if program.Then != nil {
			err = program.Then(a.ctx, *result.Route) //nolint:contextcheck // As above.
		}
		out.SourceID = result.Route.ReceiverID + "." + program.Input
		out.UndoID = p.remember(before, result)
		return out, err
	}
	s := newStream(req.Item, program, *result.Route, p.now())
	if len(program.TrackIDs) > 0 {
		at, err := program.start(req.Item)
		if err != nil {
			return nil, err
		}
		s.queue = newQueue(program.TrackIDs, at, req.Item.Shuffle)
	}
	p.replace(s)
	out.StreamID = s.id
	out.UndoID = p.remember(before, result)
	return out, nil
}

// replace adds a stream on a receiver that the house just gave to it.
func (p *Player) replace(s *stream) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if old := p.at(s.route.ReceiverID); old != nil {
		p.drop(old, errStopped)
	}
	p.add(s)
}

// leaveTo ends yamusi's music on a receiver that is about to play something from a server by itself.
func (p *Player) leaveTo(receiverID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if old := p.at(receiverID); old != nil {
		p.drop(old, errStopped)
	}
	p.house.Own(receiverID, false)
}

// settleOrLeave is settle, unless there is only a question, so that nothing changed.
func (a *action) settleOrLeave(result *house.Result, err error, chosen func(string) bool) {
	if _, isQuestion := errors.AsType[*model.Conflict](err); !isQuestion || result != nil {
		a.settle(result, nil, chosen)
	}
}

// enqueue adds songs to the queues that play in the zones. done is false if nothing plays there, so that the songs can
// start right away.
func (p *Player) enqueue(ctx context.Context, req PlayRequest, program *Program) (out *Outcome, done bool, err error) {
	if len(program.TrackIDs) == 0 {
		return nil, false, invalid("only songs can be queued")
	}
	tracks := program.TrackIDs
	if at, err := program.start(req.Item); err == nil && req.Item.Shuffle {
		mixed := newQueue(tracks, at, true)
		tracks = nil
		for _, e := range mixed.entries {
			tracks = append(tracks, e.Track)
		}
	}
	lengths, err := p.lengths(ctx, tracks) // Now, so that the time left never disappears for a moment.
	if err != nil {
		return nil, false, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	streams, others, err := p.playing(ctx, req.ZoneIDs)
	if err != nil {
		return nil, false, err
	}
	if len(streams) == 0 {
		if len(others) > 0 {
			return nil, false, invalid("this source has no queue. Play the song now instead")
		}
		return nil, false, nil
	}
	var hear []string
	for _, s := range streams {
		hear = union(hear, s.route.ZoneIDs)
	}
	before := p.beforeEdit()
	if conflict := p.together(commandEdit, req.ZoneIDs, req.Resolve, hear); conflict != nil {
		return nil, false, conflict
	}
	out = &Outcome{Added: true}
	for _, s := range streams {
		if s.queue == nil {
			continue
		}
		before.note(s)
		s.queue.add(tracks, req.Mode == ModeNext)
		s.queue.learn(lengths)
		out.StreamID = s.id
		p.edited(s, true)
	}
	if out.StreamID == "" {
		return nil, false, invalid("a station has no queue. Play the song now instead")
	}
	out.UndoID = p.rememberEdit(before)
	signal(p.unmeasured) // The library can have changed since.
	return out, true, nil
}

// PowerOn turns zones on. Nothing starts to play. See house.PowerOn.
func (p *Player) PowerOn(ctx context.Context, zones []string, resolve string) (*Outcome, error) {
	asked, done := p.arrive(zones, resolve)
	defer done()
	result, err := p.house.PowerOn(ctx, zones, resolve)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.choose(*asked)
	return newOutcome(result), nil
}

// JoinRequest asks that more zones hear a stream.
type JoinRequest struct {
	// StreamID can also be a source that yamusi doesn't own.
	StreamID string
	ZoneIDs  []string
	Resolve  string
}

// Join adds zones to a stream. The music goes on without a break where that is possible.
func (p *Player) Join(ctx context.Context, req JoinRequest) (*Outcome, error) {
	if err := p.available(); err != nil {
		return nil, err
	}
	connect := house.ConnectRequest{ZoneIDs: req.ZoneIDs, Resolve: req.Resolve}
	p.mu.Lock()
	s := p.find(req.StreamID)
	p.mu.Unlock()
	if s == nil {
		sources := p.house.Sources()
		i := slices.IndexFunc(sources, func(one house.Source) bool { return one.ID == req.StreamID })
		if i < 0 {
			return nil, gone("find a stream to join")
		}
		connect.Input, connect.ReceiverID = sources[i].Input, sources[i].ReceiverID
		// The house adds the zones that hear it now. This list can be older than somebody's remote control.
		connect.Keep = sources[i].ReceiverID
	}
	a, err := p.begin(ctx, req.ZoneIDs, claim{keep: req.StreamID, resolve: req.Resolve})
	if err != nil {
		return nil, err
	}
	defer a.end()
	before := a.moment(req.ZoneIDs)
	if s != nil {
		p.mu.Lock()
		alive := p.has(s)
		connect.Keep = s.route.ReceiverID
		p.mu.Unlock()
		if !alive {
			return nil, gone("find a stream to join")
		}
	}
	result, err := p.house.Connect(a.ctx, connect) //nolint:contextcheck // a.ctx comes from ctx.
	if result != nil {
		a.settle(result, s, chosen(req.ZoneIDs, req.Resolve))
	}
	if err != nil {
		return nil, err
	}
	out := newOutcome(result)
	out.UndoID = p.remember(before, result)
	if s != nil {
		out.StreamID = s.id
	}
	return out, nil
}

// StopRequest asks for silence in zones.
type StopRequest struct {
	ZoneIDs []string
	// Off also turns the zones off.
	Off     bool
	Resolve string
}

// Stop ends what the zones play. Others that hear the same go on, if need be from another receiver.
func (p *Player) Stop(ctx context.Context, req StopRequest) (*Outcome, error) {
	a, err := p.begin(ctx, req.ZoneIDs, claim{resolve: req.Resolve})
	if err != nil {
		return nil, err
	}
	defer a.end()
	before := a.moment(req.ZoneIDs)
	result, err := p.house.Release(a.ctx, house.ReleaseRequest{ //nolint:contextcheck // a.ctx comes from ctx.
		ZoneIDs: req.ZoneIDs, Off: req.Off, Resolve: req.Resolve,
	})
	a.settleOrLeave(result, err, chosen(req.ZoneIDs, req.Resolve))
	if err != nil {
		return nil, err
	}
	out := newOutcome(result)
	out.UndoID = p.remember(before, result)
	return out, nil
}

// AllOff turns off every zone that can be reached.
func (p *Player) AllOff(ctx context.Context) (*Outcome, error) {
	if err := p.available(); err != nil {
		return nil, err
	}
	var all []string // Also those that seem to be off, because that can be a few seconds old.
	for _, r := range p.house.Receivers() {
		for _, z := range r.Zones {
			if r.Online {
				all = append(all, z.ID)
			}
		}
	}
	if len(all) == 0 {
		return &Outcome{}, nil
	}
	return p.Stop(ctx, StopRequest{ZoneIDs: all, Off: true})
}

// Sleep turns off zones whose sleep timer ended. It returns those that didn't do it. It is for house.Options.OnSleep.
func (p *Player) Sleep(ctx context.Context, zoneIDs []string) (failed []string) {
	out, err := p.Stop(ctx, StopRequest{ZoneIDs: zoneIDs, Off: true, Resolve: house.ResolveAuto})
	switch {
	case errors.Is(err, ErrSuperseded):
		return nil // Somebody wants something else there now.
	case err != nil:
		p.log.Warn("the sleep timer couldn't turn off zones", "zones", zoneIDs, "error", err)
		return zoneIDs
	}
	for _, z := range out.Failed {
		failed = append(failed, z.ZoneID)
	}
	return failed
}

// ResumeRequest asks to go on with a stream that gave way.
type ResumeRequest struct {
	// ID is that of a model.Resumable.
	ID string
	// ZoneIDs are the zones to play in. Empty means the ones it had.
	ZoneIDs []string
	Resolve string
}

// Resume goes on where a stream gave way.
func (p *Player) Resume(ctx context.Context, req ResumeRequest) (*Outcome, error) {
	if err := p.available(); err != nil {
		return nil, err
	}
	find := func() (*parked, []string) {
		for _, one := range p.parked {
			if one.id == req.ID {
				return one, p.existing(one.route.ZoneIDs)
			}
		}
		return nil, nil
	}
	// already is for the second of two people who press the same button. mu is held.
	already := func() (*Outcome, error) {
		s := p.find(req.ID)
		if s == nil {
			return nil, gone("find a queue to resume")
		}
		return &Outcome{StreamID: s.id}, nil
	}
	p.mu.Lock()
	old, zones := find()
	if old == nil {
		defer p.mu.Unlock()
		return already()
	}
	p.mu.Unlock()
	if len(req.ZoneIDs) > 0 {
		zones = req.ZoneIDs
	}
	a, err := p.begin(ctx, zones, claim{resolve: req.Resolve})
	if err != nil {
		return nil, err
	}
	defer a.end()
	p.mu.Lock()
	if old, _ = find(); old == nil {
		defer p.mu.Unlock()
		return already()
	}
	p.mu.Unlock()
	before := a.moment(zones)
	result, err := p.house.Connect(a.ctx, house.ConnectRequest{ZoneIDs: zones, Resolve: req.Resolve}) //nolint:contextcheck // a.ctx comes from ctx.
	a.settleOrLeave(result, err, chosen(zones, req.Resolve))
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if old, _ = find(); old == nil { // Somebody gave it up meanwhile.
		p.house.Own(result.Route.ReceiverID, false)
		return nil, gone("find a queue to resume")
	}
	p.parked = slices.DeleteFunc(p.parked, func(one *parked) bool { return one == old })
	s := old.copy()
	s.begin(*result.Route, true, p.now())
	if at := p.at(s.route.ReceiverID); at != nil {
		p.drop(at, errStopped)
	}
	p.add(s)
	out := newOutcome(result)
	out.StreamID, out.UndoID = s.id, p.rememberLocked(before, result)
	if out.UndoID != "" {
		p.undos[len(p.undos)-1].resumed = old
	}
	return out, nil
}

// begin puts a copy of a stream on a new route.
func (s *stream) begin(route house.Route, playing bool, now time.Time) {
	s.route, s.next, s.done, s.now = route, nil, unknown, load{}
	s.goal = point{load: s.goal.load + 1, playing: playing}
	s.status, s.posAt = model.StatePaused, now
	if playing {
		s.status = model.StateLoading
	}
}

// Dismiss gives up a resumable.
func (p *Player) Dismiss(id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, old := range p.parked {
		if old.id == id {
			p.parked = slices.Delete(p.parked, i, i+1)
			p.forget(old)
			p.changed()
			return nil
		}
	}
	return gone("dismiss a queue")
}

// Wait returns when a stream has ended: nil if its music was over, or else an error that says why. It is for
// announcements and schedules.
func (p *Player) Wait(ctx context.Context, streamID string) error {
	p.mu.Lock()
	s := p.find(streamID)
	p.mu.Unlock()
	if s == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-s.ctx.Done():
	}
	cause := context.Cause(s.ctx) //nolint:contextcheck // This is about the end of the stream.
	if !errors.Is(cause, context.Canceled) || p.base.Err() != nil {
		return cause
	}
	return nil
}
