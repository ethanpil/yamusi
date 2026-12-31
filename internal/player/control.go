package player

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// Commands of Control.
const (
	CommandPause    = "pause"
	CommandResume   = "resume"
	CommandNext     = "next"
	CommandPrevious = "previous"
	CommandSeek     = "seek"
	// CommandJump goes to an entry of the queue.
	CommandJump = "jump"
	// CommandShuffle and CommandRepeat go to the next mode of a source that yamusi doesn't own.
	CommandShuffle = "shuffle"
	CommandRepeat  = "repeat"

	// commandEdit stands for changes of the queue. It isn't one for Control.
	commandEdit = "edit"
	// commandTune stands for another station. It isn't one either.
	commandTune = "tune"
)

var commands = []string{
	CommandPause, CommandResume, CommandNext, CommandPrevious, CommandSeek, CommandJump, CommandShuffle, CommandRepeat,
}

// ControlRequest is a press of a transport button for the selected zones.
type ControlRequest struct {
	ZoneIDs []string
	Command string
	// Position is where CommandSeek goes, in seconds.
	Position float64
	// EntryID is the model.QueueItem that CommandJump goes to.
	EntryID string
	// Resolve is the ID of the chosen option of an earlier *model.Conflict, or house.ResolveAuto.
	Resolve string
}

// restartAfter is how far into a song "previous" goes back to its start instead of to the song before.
const restartAfter = 3 * time.Second

// Control changes what plays in the selected zones. It returns at once, and the receivers follow. If zones that aren't
// selected hear the same, it asks first. Sources that yamusi doesn't own get the command if they understand it.
//
// Resuming where nothing plays goes on with what gave way there last.
func (p *Player) Control(ctx context.Context, req ControlRequest) (*Outcome, error) {
	if err := p.available(); err != nil {
		return nil, err
	}
	if !slices.Contains(commands, req.Command) {
		return nil, invalid("choose what to do")
	}
	p.refreshOthers(ctx, req.ZoneIDs)
	out, others, err := p.controlStreams(ctx, req)
	if errors.Is(err, errNothingPlays) {
		if req.Command == CommandResume {
			return p.resumeLatest(ctx, req)
		}
		return nil, invalid("there is nothing to control in this zone")
	}
	done := out.StreamID != ""
	for _, o := range others {
		pressed := p.press(ctx, o, req.Command)
		done = done || pressed == nil
		if err == nil {
			err = pressed
		}
	}
	if err != nil && !done { // One that can't doesn't matter if another could.
		return nil, err
	}
	return out, nil
}

// refreshOthers makes sure that yamusi knows who hears what the receivers in some zones play by themselves.
func (p *Player) refreshOthers(ctx context.Context, zones []string) {
	p.mu.Lock()
	others := p.foreign()
	p.mu.Unlock()
	for _, o := range others {
		if overlap(o.ZoneIDs, zones) {
			p.house.Refresh(ctx, o.ReceiverID)
		}
	}
}

var errNothingPlays = errors.New("nothing plays there")

// controlStreams is Control for yamusi's own streams. It returns the others that need a request.
func (p *Player) controlStreams(ctx context.Context, req ControlRequest) (out *Outcome, others []house.Source, err error) {
	out = &Outcome{}
	p.mu.Lock()
	defer p.mu.Unlock()
	streams, others, err := p.playing(ctx, req.ZoneIDs)
	if err != nil {
		return out, nil, err
	}
	others = slices.DeleteFunc(others, func(o house.Source) bool { return !understands(o, req.Command) })
	if len(streams)+len(others) == 0 {
		return out, nil, errNothingPlays
	}
	if req.Command == CommandResume || req.Command == CommandPause {
		// Nothing to do or to ask about what plays or is paused already.
		done := req.Command == CommandResume
		streams = slices.DeleteFunc(streams, func(s *stream) bool { return s.goal.playing == done })
		others = slices.DeleteFunc(others, func(o house.Source) bool { return (o.Stream.State != model.StatePaused) == done })
	}
	var hear []string
	for _, s := range streams {
		hear = union(hear, s.route.ZoneIDs)
	}
	for _, o := range others {
		hear = union(hear, o.ZoneIDs)
	}
	if conflict := p.together(req.Command, req.ZoneIDs, req.Resolve, hear); conflict != nil {
		return out, nil, conflict
	}
	for _, s := range streams {
		if failed := p.command(s, req); failed != nil {
			err = failed
			continue
		}
		out.StreamID = s.id
	}
	return out, others, err
}

// playing finds what zones hear: yamusi's streams, also paused ones, and other sources. It waits for actions that are
// about to change that. mu is held, but not during the wait.
func (p *Player) playing(ctx context.Context, zones []string) (streams []*stream, others []house.Source, err error) {
	if len(zones) == 0 {
		return nil, nil, invalid("choose a zone")
	}
	for _, id := range zones {
		if _, err := p.house.Zone(id); err != nil {
			return nil, nil, err
		}
	}
	for {
		claims := p.reach(zones)
		if !p.recovers(claims) && !slices.ContainsFunc(p.actions, func(a *action) bool { return a.keep == nil && overlap(a.claims, claims) }) {
			break
		}
		if err := p.waitTurn(ctx); err != nil {
			return nil, nil, err
		}
	}
	for _, s := range p.streams {
		if overlap(s.route.ZoneIDs, zones) {
			streams = append(streams, s)
		}
	}
	for _, o := range p.foreign() {
		if overlap(o.ZoneIDs, zones) {
			others = append(others, o)
		}
	}
	return streams, others, nil
}

// allZones starts the ID of the option to do something in all zones that hear the music. The zones follow, so that the
// answer covers no others.
const allZones = "all:"

// together asks if zones that aren't selected hear the same. Without a question, it notes that people chose this. mu is held.
func (p *Player) together(command string, zones []string, resolve string, hear []string) *model.Conflict {
	more := without(hear, zones)
	if agreed, ok := strings.CutPrefix(resolve, allZones); ok {
		agreed, _, _ = strings.Cut(agreed, ";")
		more = without(more, strings.Split(agreed, ","))
	}
	if len(more) == 0 || resolve == house.ResolveAuto {
		if resolve != house.ResolveAuto {
			p.choose(request{zones: hear, wanted: p.now()}) // Without the answer: it can be older, and only the house carries it out.
		}
		return nil
	}
	more = without(hear, zones)
	names := p.names(more)
	words := map[string][2]string{
		CommandPause:    {"Pause in more zones?", "Pause all"},
		CommandNext:     {"Skip in more zones?", "Skip in all"},
		CommandPrevious: {"Skip in more zones?", "Skip in all"},
		CommandSeek:     {"Seek in more zones?", "Seek in all"},
		CommandJump:     {"Skip in more zones?", "Skip in all"},
		CommandResume:   {"Resume together?", "Resume together"},
		CommandShuffle:  {"Change more zones?", "Change for all"},
		CommandRepeat:   {"Change more zones?", "Change for all"},
		commandEdit:     {"Change more zones?", "Change for all"},
		commandTune:     {"Tune more zones?", "Tune all"},
	}[command]
	conflict := &model.Conflict{
		Kind: model.ConflictTogether, Title: words[0], Body: "This also affects " + names + ".",
		Options: []model.ConflictOption{{
			ID: allZones + strings.Join(more, ","), Label: words[1], ZoneIDs: union(zones, more),
		}},
	}
	if command == CommandResume {
		conflict.Kind, conflict.Body = model.ConflictPaused, "The same music is paused in "+names+"."
	}
	return conflict
}

// names lists zones for people.
func (p *Player) names(zones []string) string {
	var names []string
	for _, id := range zones {
		if _, err := p.house.Zone(id); err == nil {
			names = append(names, p.house.ZoneName(id))
		}
	}
	switch n := len(names); {
	case n == 0:
		return "other zones"
	case n == 1:
		return names[0]
	case n <= 3:
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	default:
		return strings.Join(names[:2], ", ") + " and more"
	}
}

// command changes the goal of a stream. mu is held.
func (p *Player) command(s *stream, req ControlRequest) error {
	now := p.now()
	if req.Command == CommandShuffle || req.Command == CommandRepeat {
		return invalid("change this in the queue instead")
	}
	if s.queue == nil && req.Command != CommandPause && req.Command != CommandResume {
		return invalid("this source can't skip or seek")
	}
	paused := !s.goal.playing
	switch req.Command {
	case CommandPause:
		if !s.goal.playing {
			return nil
		}
		s.goal.playing = false
		s.rest(now, p.speed, model.StatePaused)
		s.next, s.ready = nil, nil
	case CommandResume:
		s.goal.playing = true
		if !s.done.playing { // Otherwise, the receiver hasn't even been told to pause.
			s.restart()
		}
		s.rest(now, p.speed, model.StateLoading)
	case CommandNext:
		next, ok := s.queue.after()
		if !ok {
			return invalid("this is the last song")
		}
		p.countPlay(s)
		s.goTo(next, now, p.speed)
	case CommandPrevious:
		before, ok := s.queue.before()
		p.countPlay(s)
		if !ok || s.position(now, p.speed) > restartAfter {
			before = s.queue.index
		}
		s.goTo(before, now, p.speed)
	case CommandJump:
		index, ok := s.queue.find(req.EntryID)
		if !ok {
			return gone("find a song to play")
		}
		p.countPlay(s)
		s.goTo(index, now, p.speed)
	case CommandSeek:
		at := time.Duration(max(0, req.Position) * float64(time.Second))
		if s.length > 0 {
			at = min(at, s.length-time.Second)
		}
		status := s.status
		if s.goal.playing {
			status = model.StateLoading
		}
		s.sync(now, p.speed, at, status)
		s.restart()
	}
	if paused && s.goal.playing {
		p.house.Resumed(s.route.ZoneIDs)
	}
	s.problem, s.failures, s.retried, s.troubled, s.over = "", 0, false, time.Time{}, false
	s.change(errChanged)
	p.save(s, false)
	p.changed()
	return nil
}

// understands reports whether a command can make sense for something that the receiver plays by itself. For a tuner, the
// next song is the next preset.
func understands(source house.Source, command string) bool {
	return source.Network || source.Input == yxc.InputTuner && (command == CommandNext || command == CommandPrevious)
}

// press passes a command on to something that the receiver plays by itself.
func (p *Player) press(ctx context.Context, source house.Source, command string) error {
	if source.Input == yxc.InputTuner {
		return p.house.SwitchTunerPreset(ctx, source.ReceiverID, command == CommandNext)
	}
	if command == CommandShuffle || command == CommandRepeat {
		receiver, err := p.house.Player(source.ReceiverID)
		if err != nil {
			return err
		}
		return receiver.NextMode(ctx, command == CommandShuffle)
	}
	key, ok := map[string]string{
		CommandPause: yxc.PlaybackPause, CommandResume: yxc.PlaybackPlay,
		CommandNext: yxc.PlaybackNext, CommandPrevious: yxc.PlaybackPrevious,
	}[command]
	if !ok {
		return invalid("this source can't seek")
	}
	if command == CommandPause && !source.Stream.CanPause {
		key = yxc.PlaybackStop // Stations.
	}
	receiver, err := p.house.Player(source.ReceiverID)
	if err != nil {
		return err
	}
	return receiver.Press(ctx, key)
}

func (p *Player) resumeLatest(ctx context.Context, req ControlRequest) (*Outcome, error) {
	p.mu.Lock()
	id := ""
	for _, old := range p.parked { // The latest is first.
		if overlap(old.route.ZoneIDs, req.ZoneIDs) {
			id = old.id
			break
		}
	}
	p.mu.Unlock()
	if id == "" {
		return nil, invalid("there is nothing to resume in this zone")
	}
	return p.Resume(ctx, ResumeRequest{ID: id, ZoneIDs: req.ZoneIDs, Resolve: req.Resolve})
}
