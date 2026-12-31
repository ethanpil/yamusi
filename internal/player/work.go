package player

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/media"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/store"
)

// work makes the receiver do what the stream should do, until the stream ends. It wakes up when the goal changes, when
// the receiver does something, and when the next thing is due.
func (p *Player) work(s *stream) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.kick:
		case <-timer.C:
		}
		ctx, ok := p.beginStep(s)
		if !ok {
			continue // Whoever holds the stream wakes it up afterward.
		}
		wait := p.step(ctx, s)
		p.endStep(s)
		timer.Stop()
		if wait > 0 {
			timer.Reset(wait)
		}
	}
}

func (p *Player) beginStep(s *stream) (context.Context, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.held > 0 || s.recovering || !p.has(s) {
		return nil, false
	}
	ctx, cancel := context.WithCancelCause(s.ctx)
	s.working, s.cancel = true, cancel
	return ctx, true
}

func (p *Player) endStep(s *stream) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s.cancel(nil)
	s.working, s.cancel = false, nil
	if s.held > 0 {
		p.turned()
	}
}

// step does the next thing and returns when to look again. 0 means: only when something changes.
func (p *Player) step(ctx context.Context, s *stream) time.Duration {
	p.mu.Lock()
	wait := p.nod(s)
	goal, done := s.goal, s.done
	p.mu.Unlock()
	switch {
	case wait > 0:
		return wait
	case !goal.playing && done.playing:
		return p.halt(ctx, s)
	case goal.playing && (!done.playing || done.load != goal.load):
		return p.start(ctx, s)
	default:
		return p.watch(ctx, s)
	}
}

// preparation is something that a receiver can get.
type preparation struct {
	load  load
	item  media.Item
	media upnp.Media
}

// songError is a problem with the song and not with the receiver. The text goes on after "Skipped Paper Moons. ".
type songError struct {
	text string
	err  error
}

func (e *songError) Error() string { return e.text + " " + e.err.Error() }
func (e *songError) Unwrap() error { return e.err }

const (
	textMissing    = "Its file can't be reached."
	textUnplayable = "The receiver can't play it."
	// textDeleted is about a station that isn't there anymore, so trying again is pointless.
	textDeleted = "This was deleted. Play something else."
)

// order is what prepare needs to know. It is a copy, so that no lock is needed.
type order struct {
	route house.Route
	entry entry
	live  *Live
	start time.Duration
	tag   string
}

// order is called with mu held.
func (s *stream) order(e entry, start time.Duration, tag string) order {
	return order{route: s.route, entry: e, live: s.live, start: start, tag: tag}
}

// prepare finds out how to send something.
func (p *Player) prepare(ctx context.Context, o order) (*preparation, error) {
	if o.live != nil {
		item, err := o.live.Media(ctx, LiveRequest{ReceiverHost: o.route.Host, Listeners: listeners(o.route), Tag: o.tag})
		if err != nil {
			return nil, liveError(err)
		}
		now, art := o.live.Now, ""
		if now.StationID != "" && now.ArtURL != "" {
			if art, err = p.media.ArtURL(ctx, o.route.Host, media.ArtStation, now.StationID); err != nil {
				return nil, err
			}
		}
		return &preparation{
			load: load{Tag: o.tag, URL: item.URL, Length: o.live.Duration}, item: item,
			media: upnp.Media{URL: item.URL, MIME: item.MIME, Title: now.Title, Artist: now.Artist, ArtURL: art, Duration: o.live.Duration},
		}, nil
	}
	track, err := p.store.Track(ctx, o.entry.Track)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			err = &songError{text: "It was deleted.", err: err}
		}
		return nil, err
	}
	length := time.Duration(track.Duration * float64(time.Second))
	start := o.start.Truncate(time.Millisecond)
	if length > 0 {
		start = min(start, length-time.Second)
	}
	if start < time.Second {
		start = 0 // From the start, the file can be sent as it is.
	}
	item, err := p.media.Track(ctx, media.TrackRequest{
		ReceiverHost: o.route.Host, TrackID: o.entry.Track, Listeners: listeners(o.route), Start: start, Tag: o.tag,
	})
	switch {
	case errors.Is(err, media.ErrUnavailable), errors.Is(err, store.ErrNotFound):
		return nil, &songError{text: textMissing, err: err}
	case err != nil:
		return nil, err
	}
	art, err := p.media.ArtURL(ctx, o.route.Host, media.ArtTrack, o.entry.Track)
	if err != nil {
		p.log.Debug("no picture for a receiver", "error", err)
	}
	return &preparation{
		load: load{Tag: o.tag, Entry: o.entry.ID, URL: item.URL, Start: start, Length: length, Format: item.Format},
		item: item,
		media: upnp.Media{
			URL: item.URL, MIME: item.MIME, Title: track.Title, Artist: track.Artist, Album: track.Album, ArtURL: art,
			Duration: item.Duration, Size: item.Size, Seekable: item.Seekable,
		},
	}, nil
}

// start sends the current song to the receiver, from the stream's position on.
func (p *Player) start(ctx context.Context, s *stream) time.Duration {
	if err := p.revive(ctx, s); err != nil {
		return p.startFailed(ctx, s, err)
	}
	p.mu.Lock()
	if ctx.Err() != nil {
		p.mu.Unlock()
		return 0 // Such as a pause that came just before.
	}
	want := s.goal.load
	e := entry{}
	if s.queue != nil {
		e = s.queue.current()
	}
	s.rest(p.now(), p.speed, model.StateLoading)
	q := s.order(e, s.pos, newTag())
	p.mu.Unlock()
	p.changed()

	ready, err := p.prepare(ctx, q)
	if err != nil {
		return p.startFailed(ctx, s, err)
	}
	receiver, err := p.house.Player(q.route.ReceiverID)
	if err != nil {
		return p.startFailed(ctx, s, err)
	}
	p.mu.Lock()
	if ctx.Err() != nil {
		p.mu.Unlock()
		return 0
	}
	// From here on, there may be sound.
	s.done.playing = true
	s.next, s.ready, s.recheck, s.disturbed = nil, nil, false, false
	s.now, s.length, s.badFetches, s.brokeOff, s.delivered = ready.load, ready.load.Length, 0, false, false
	s.pos, s.began = ready.load.Start, p.now()
	s.seen, s.seenAt = -1, time.Time{}
	s.tell(ready.load)
	p.save(s, false)
	announces := s.item.Kind == "announcement"
	p.mu.Unlock()
	if announces {
		// Now, because the program can end at any time. If the next start doesn't recognize the address, it takes the
		// announcement for another app's music, and leaves the zones to it.
		p.saveNow(ctx, s)
	}

	if err = receiver.Start(ctx, ready.media); err != nil {
		return p.startFailed(ctx, s, err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.route.ReceiverID != q.route.ReceiverID && p.at(q.route.ReceiverID) == nil {
		p.house.Own(q.route.ReceiverID, false) // The music moved in the meantime.
	}
	s.settled = p.now()
	if s.goal.load == want {
		s.done.load = want
		s.problem, s.troubled = "", time.Time{}
		p.save(s, false)
	}
	return time.Millisecond // Look at once whether it plays.
}

func liveError(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return &songError{text: textDeleted, err: err}
	}
	return &songError{text: textUnplayable, err: err}
}

// revive finds out again what a station is after a restart.
func (p *Player) revive(ctx context.Context, s *stream) error {
	p.mu.Lock()
	item, known := s.item, s.queue != nil || s.live != nil
	p.mu.Unlock()
	if known {
		return nil
	}
	program, err := p.resolve(ctx, item)
	if err == nil && program.Live == nil {
		err = errors.New("the item isn't live anymore")
	}
	if err != nil {
		return liveError(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s.live, s.show = program.Live, program.Live.Now
	return nil
}

// startFailed decides whose fault it is that nothing plays.
func (p *Player) startFailed(ctx context.Context, s *stream, err error) time.Duration {
	cause := context.Cause(ctx)
	if ctx.Err() != nil && !errors.Is(cause, errUnreadable) {
		return 0
	}
	p.log.Info("music didn't start", "stream", s.id, "error", err)
	if errors.Is(cause, errUnreadable) {
		err = &songError{text: textMissing, err: cause}
	}
	_, refused := errors.AsType[*upnp.ActionError](err)
	if refused || errors.Is(err, house.ErrNotStarted) {
		err = &songError{text: textUnplayable, err: err}
	}
	p.mu.Lock()
	receiverID := s.route.ReceiverID
	p.mu.Unlock()
	song, isSong := errors.AsType[*songError](err)
	if isSong {
		// Perhaps someone switched the receiver to something else meanwhile.
		o, ok := p.look(ctx, receiverID)
		p.mu.Lock()
		defer p.mu.Unlock()
		if ctx.Err() != nil && !errors.Is(cause, errUnreadable) {
			return 0
		}
		if !ok {
			return p.trouble(s) // The song isn't to blame.
		}
		switch v := s.judge(o, p.speed, p.pace); v {
		case left, taken, offline, unclear:
			s.settled = p.now()
			return p.act(s, v, o)
		}
		if s.busy > 0 {
			return p.pace.retry // An action changes the receiver.
		}
		return p.songFailed(s, song.text)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.trouble(s)
}

// trouble notes that a receiver can't be used now, and gives up after a while. mu is held.
func (p *Player) trouble(s *stream) time.Duration {
	if s.troubled.IsZero() {
		s.troubled = p.now()
	}
	text := p.receiverName(s.route.ReceiverID) + " doesn't answer."
	if s.status == model.StatePlaying {
		s.rest(p.now(), p.speed, model.StateLoading)
	}
	if s.problem != text {
		s.problem = text
		p.changed()
	}
	if s.busy == 0 && p.now().Sub(s.troubled) > p.pace.grace {
		p.park(s, p.receiverName(s.route.ReceiverID)+" doesn't answer")
		return 0
	}
	return p.pace.retry
}

func (p *Player) receiverName(id string) string {
	r, err := p.house.Receiver(id)
	if err != nil {
		return "The receiver"
	}
	return model.Isolated(r.Name)
}

// maxFailures is how many songs in a row may fail. Then something else is wrong.
const maxFailures = 3

// songFailed goes on with the next song, or stops. mu is held.
func (p *Player) songFailed(s *stream, why string) time.Duration {
	now := p.now()
	if s.queue == nil {
		if why == textDeleted {
			p.giveUp(s, why)
			return 0
		}
		s.failures++
		if s.failures < maxFailures {
			s.restart()
			return p.pace.retry
		}
		p.giveUp(s, "This doesn't play now. Try again later.")
		return 0
	}
	if s.failures == 0 {
		s.firstFailed = s.queue.current().ID
	}
	s.failures++
	failedID := s.queue.current().Track
	next, ok := s.queue.after()
	if !ok || s.failures >= maxFailures || len(s.queue.entries) == 1 {
		text := "This song doesn't play. " + why
		if s.failures > 1 {
			text = "These songs don't play. Check your music folders."
			if first, ok := s.queue.find(s.firstFailed); ok { // It can be gone, or somewhere else.
				s.queue.index = first
			}
		}
		p.giveUp(s, text)
		return 0
	}
	p.goRun(func(ctx context.Context) { p.tellSkipped(ctx, failedID, why) })
	s.goTo(next, now, p.speed)
	s.done.playing = true // Nobody knows, so better stop it first.
	p.save(s, false)
	p.changed()
	return time.Millisecond
}

func (p *Player) tellSkipped(ctx context.Context, trackID, why string) {
	title := "a song"
	if track, err := p.store.Track(ctx, trackID); err == nil {
		title = track.Title
	}
	p.Notify(LevelWarning, fmt.Sprintf("Skipped %s. %s", model.Isolated(title), why))
}

// giveUp pauses the stream with an error. mu is held.
func (p *Player) giveUp(s *stream, text string) {
	s.fresh()
	s.sync(p.now(), p.speed, 0, model.StatePaused)
	s.heard, s.failures = 0, 0
	s.goal.playing = false
	s.problem = text
	p.save(s, false)
	signal(s.kick)
	p.changed()
}

// halt pauses. If the receiver doesn't do that, it stops. Playing on starts again at the position in both cases,
// because receivers often begin the song anew after a pause. A stream that is over leaves nothing to play on.
func (p *Player) halt(ctx context.Context, s *stream) time.Duration {
	p.mu.Lock()
	receiverID, canPause := s.route.ReceiverID, !s.endless() && s.now.Tag != "" && !s.over
	s.done.playing = false
	p.mu.Unlock()
	receiver, err := p.house.Player(receiverID)
	if err != nil {
		return 0
	}
	quiet := false
	if canPause {
		if err := receiver.Pause(p.base); err == nil { //nolint:contextcheck // A canceled request would overlap with the next.
			quiet = p.isQuiet(ctx, receiverID)
		}
	}
	if !quiet {
		err = receiver.Stop(p.base) //nolint:contextcheck // As above.
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s.settled = p.now()
	_, refused := errors.AsType[*upnp.ActionError](err)
	if err != nil && !refused && s.ctx.Err() == nil {
		s.done.playing = true
		return p.trouble(s)
	}
	s.answers()
	if s.over {
		p.finish(s)
	}
	p.changed()
	return 0
}

// isQuiet waits a moment for a pause.
func (p *Player) isQuiet(ctx context.Context, receiverID string) bool {
	for range 4 {
		o, ok := p.look(ctx, receiverID)
		if state := report(o); ok && (state == model.StatePaused || state == model.StateStopped) {
			return true
		}
		if sleep(ctx, p.pace.loading/2) != nil {
			return true // Something else is wanted by now, and it doesn't depend on this.
		}
	}
	return false
}

// look asks the receiver. ok is false if it doesn't answer.
func (p *Player) look(ctx context.Context, receiverID string) (o house.Observation, ok bool) {
	receiver, err := p.house.Player(receiverID)
	if err != nil || ctx.Err() != nil && !errors.Is(context.Cause(ctx), errUnreadable) {
		return o, false
	}
	o, err = receiver.Look(p.base) //nolint:contextcheck // A canceled request would overlap with the next.
	return o, err == nil
}

// watch compares what the receiver does with what it should do.
func (p *Player) watch(ctx context.Context, s *stream) time.Duration {
	receiver, err := p.house.Player(s.receiverID(p))
	if err != nil { // Somebody removed it.
		p.mu.Lock()
		defer p.mu.Unlock()
		p.park(s, "Receiver removed")
		return 0
	}
	o := receiver.Last()
	p.mu.Lock()
	ask := p.needsLook(s, o)
	old := !o.At.After(s.settled)
	p.mu.Unlock()
	if ask {
		var ok bool
		if o, ok = p.look(ctx, o.ReceiverID); ctx.Err() != nil {
			return 0
		} else if !ok {
			if o = receiver.Last(); o.Online {
				return p.pace.retry // It may only be busy.
			}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return 0
	}
	v := s.judge(o, p.speed, p.pace)
	if old && !ask && v != left && v != offline && v != unclear {
		return 0 // It is from before the last command. The next observation wakes this up.
	}
	return p.act(s, v, o)
}

func (s *stream) receiverID(p *Player) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return s.route.ReceiverID
}

// needsLook reports whether the last observation isn't enough: because something should have happened since, or because
// it is a surprise, which may be out of date by now. mu is held.
func (p *Player) needsLook(s *stream, o house.Observation) bool {
	if o.Changing || !o.Online {
		return false
	}
	if s.goal.playing && (s.status == model.StateLoading || s.overdue(p.now(), p.speed) >= 0 || !o.At.After(s.settled)) {
		return true
	}
	switch s.judge(o, p.speed, p.pace) {
	case asExpected, plays, left, unclear:
		return false
	}
	return true
}

// act does what follows from an observation. mu is held.
func (p *Player) act(s *stream, v verdict, o house.Observation) time.Duration {
	now := p.now()
	switch v {
	case unclear:
		return p.pace.loading
	case offline, left, taken:
		if s.busy > 0 {
			return p.pace.loading // The action that is going on says what becomes of it.
		}
		switch v {
		case offline:
			return p.vanished(s)
		case left:
			p.chooseSwitched(s, o, v)
			return p.leave(s, o)
		}
		p.chooseSwitched(s, o, v)
		p.park(s, "Another app plays in "+p.zoneName(s.route))
		return 0
	}
	if !s.troubled.IsZero() {
		s.answers()
		p.changed()
	}
	if s.busy == 0 && len(without(s.route.ZoneIDs, o.ZoneIDs)) > 0 {
		p.chooseSwitched(s, o, v)
	}
	if !p.followZones(s, o) {
		return p.pace.loading
	}
	switch v {
	case loads:
		if s.status != model.StateLoading {
			s.rest(now, p.speed, model.StateLoading)
			p.changed()
		}
		if now.Sub(s.began) > p.pace.begin {
			return p.songFailed(s, "It didn't load in time.")
		}
		return p.pace.loading
	case plays:
		return p.playsOn(s, o)
	case wentOn:
		began := now
		if o.Position != nil {
			began = o.At.Add(-p.inTime(*o.Position))
		}
		// It should have stopped, but a timer came too late, or the receiver didn't listen.
		tired := p.house.SleepsAfterSong(s.withLost(), began.Add(-house.SongSoon))
		p.advance(s)
		p.house.SongOver(tired)
		return time.Millisecond // Judge again, with the new song.
	case ended:
		p.countPlay(s)
		if s.status == model.StatePlaying || s.delivered {
			s.failures = 0 // Also if it was too short for playsOn to be sure.
		}
		next, ok := 0, false
		if s.queue != nil {
			next, ok = s.queue.following()
		}
		if !ok {
			if s.busy > 0 {
				return p.pace.loading
			}
			p.songOver(s)
			p.finish(s)
			return 0
		}
		s.goTo(next, now, p.speed)
		p.songOver(s)
		p.save(s, false)
		p.changed()
		return time.Millisecond
	case wrongSong, interrupted:
		if v == wrongSong && s.overdue(now, p.speed) > -nearEnd(s.length) && p.endsForSome(s) {
			return p.act(s, ended, o) // The receiver plays the next song, although it was told to forget it.
		}
		if s.busy > 0 {
			s.disturbed = true
			return p.pace.loading
		}
		if !s.goal.playing {
			s.goal.playing = true
		}
		s.rest(now, p.speed, model.StateLoading)
		s.restart()
		return time.Millisecond
	case failed:
		if s.retried || o.Error != "" && s.status == model.StateLoading {
			return p.songFailed(s, textUnplayable)
		}
		s.retried = true
		s.rest(now, p.speed, model.StateLoading)
		s.restart()
		return time.Millisecond
	case halted:
		p.haltedByOthers(s, o)
	case resumed:
		s.goal.playing, s.done.playing = true, true
		if at, ok := s.at(o); !ok || (at-s.pos).Abs() > 3*time.Second || s.done.load != s.goal.load {
			// It began anew, or somewhere else than people see.
			s.restart()
			s.status = model.StateLoading
			return time.Millisecond
		}
		return p.playsOn(s, o)
	}
	return 0
}

// at returns the position in the song that an observation tells.
func (s *stream) at(o house.Observation) (time.Duration, bool) {
	if o.Position == nil {
		return 0, false
	}
	return s.now.Start + *o.Position, true
}

func (p *Player) haltedByOthers(s *stream, o house.Observation) {
	at := s.position(o.At, p.speed)
	if seen, ok := s.at(o); ok && report(o) == model.StatePaused {
		at = seen
	}
	s.goal.playing, s.done.playing = false, false
	if report(o) == model.StateStopped {
		s.stoppedAt = p.now()
	}
	s.sync(p.now(), p.speed, at, model.StatePaused)
	s.next, s.ready = nil, nil
	p.save(s, false)
	p.changed()
}

// maxDrift is how far the clock may be off. Receivers report whole seconds.
const maxDrift = 1500 * time.Millisecond

// playsOn keeps the clock right and gives the receiver the next song in time. mu is held.
func (p *Player) playsOn(s *stream, o house.Observation) time.Duration {
	now := p.now()
	if s.length == 0 && s.queue != nil && o.Duration > 0 {
		s.length = s.now.Start + o.Duration
	}
	expected := s.position(o.At, p.speed)
	at, told := s.at(o)
	if told {
		if s.length > 0 {
			at = min(at, s.length)
		}
		if at != s.seen {
			s.seen, s.seenAt = at, o.At
		} else if o.At.Sub(s.seenAt) > p.pace.stall {
			p.log.Info("a receiver got stuck", "receiver", o.ReceiverID, "position", at)
			s.seenAt = o.At
			return p.act(s, failed, o)
		}
	} else {
		at = expected
	}
	if s.status != model.StatePlaying || (at-expected).Abs() > maxDrift {
		s.sync(o.At, p.speed, at, model.StatePlaying)
		s.problem = ""
		p.changed()
	}
	s.disturbed = false
	if heard := s.heard + s.passed(now, p.speed); heard > 3*time.Second && (!s.endless() || now.Sub(s.began) > p.pace.begin) {
		s.failures, s.retried = 0, false
	}
	if s.playsLongEnough(now, p.speed) {
		p.countPlay(s)
	}
	if s.recheck {
		s.recheck = false
		p.checkFormat(s)
	}
	p.prepareNext(s)
	return p.nextCheck(s, now)
}

// nextCheck returns when something is due.
func (p *Player) nextCheck(s *stream, now time.Time) time.Duration {
	wait := p.pace.tick
	soon := func(in time.Duration) {
		if in > 0 {
			wait = min(wait, in+time.Millisecond)
		}
	}
	if s.length > 0 {
		left := s.length - s.position(now, p.speed)
		if left <= 0 {
			return min(p.pace.loading, p.pace.tick)
		}
		soon(p.inTime(left))
		soon(p.inTime(left - p.pace.ahead))
	}
	if !s.counted {
		soon(p.inTime(s.countsAfter() - s.heard - s.passed(now, p.speed)))
	}
	return wait
}

// advance takes note that the receiver plays the next song. mu is held.
func (p *Player) advance(s *stream) {
	now, playing := p.now(), s.goal.playing
	p.countPlay(s)
	s.failures = 0
	following, ok := s.queue.following()
	index, there := s.queue.find(s.next.Entry)
	if !ok && there {
		following, ok = index, true
	}
	if !ok { // The queue was cleared, and the receiver didn't take note.
		s.over, s.goal.playing, s.done.playing = true, false, true
		return
	}
	next := *s.next
	s.goTo(following, now, p.speed)
	if there && following == index && next.Entry == s.queue.current().ID {
		s.goal.load = s.done.load // It is there already.
		s.now, s.length = next, next.Length
		s.pos, s.began, s.seen = next.Start, now, -1
	}
	if !playing { // It was paused right then.
		s.goal.playing, s.status = false, model.StatePaused
	}
	p.save(s, false)
	p.changed()
}

// countPlay records the song once it was played long enough. mu is held.
func (p *Player) countPlay(s *stream) {
	if s.counted || s.queue == nil || !s.playsLongEnough(p.now(), p.speed) {
		return
	}
	s.counted = true
	p.save(s, false) // Now, so that a restart doesn't count it again.
	track := s.queue.current().Track
	p.goRun(func(ctx context.Context) {
		if err := p.store.RecordPlay(ctx, track); err != nil && ctx.Err() == nil && !errors.Is(err, store.ErrNotFound) {
			p.log.Warn("couldn't record a play", "error", err)
		}
	})
}

// finish ends a stream whose music is over. mu is held.
func (p *Player) finish(s *stream) {
	p.house.Own(s.route.ReceiverID, false)
	p.drop(s, nil)
}

// prepareNext gives the receiver the song that follows, shortly before the end. It does one part at a time in the
// background. mu is held.
func (p *Player) prepareNext(s *stream) {
	if s.queue == nil || s.length == 0 || !s.goal.playing || s.done != s.goal || s.telling {
		return
	}
	want := ""
	index, ok := s.queue.following()
	if ok && p.endsForSome(s) {
		ok = false
	}
	if ok {
		want = s.queue.entries[index].ID
	}
	if s.ready != nil && s.ready.load.Entry != want {
		s.ready = nil
	}
	left := s.length - s.position(p.now(), p.speed)
	switch {
	case s.next != nil && s.next.Entry == want, s.next == nil && want == "", s.noNext == want && s.next == nil:
		return
	case left > p.pace.ahead && s.next == nil, s.ready != nil, left < time.Second:
		return // Too early, already on its way, or too late: then watch starts it.
	}
	q := s.order(entry{}, 0, newTag())
	if ok {
		q.entry = s.queue.entries[index]
	}
	mark := &preparation{load: load{Entry: want}}
	s.ready = mark
	p.goRun(func(context.Context) { p.sendNext(s, q, mark) })
}

// sendNext runs beside the stream's goroutine, because a conversion can take long. It sends nothing if the stream has
// other plans by then.
func (p *Player) sendNext(s *stream, q order, mark *preparation) {
	ctx := s.ctx
	current := func() bool { return s.ready == mark && s.done == s.goal && s.held == 0 && p.has(s) }
	giveUp := func(err error) {
		p.log.Debug("no gapless change to the next song", "stream", s.id, "error", err)
		p.mu.Lock()
		defer p.mu.Unlock()
		if s.ready == mark {
			s.ready, s.noNext = nil, mark.load.Entry
		}
	}
	var next *preparation
	if q.entry.ID != "" {
		var err error
		if next, err = p.prepare(ctx, q); err == nil {
			err = p.media.Prepare(ctx, next.item)
		}
		if err != nil {
			giveUp(err)
			return
		}
	}
	receiver, err := p.house.Player(q.route.ReceiverID)
	if err != nil {
		giveUp(err)
		return
	}
	p.mu.Lock()
	if !current() || s.length-s.position(p.now(), p.speed) < time.Second {
		if s.ready == mark {
			s.ready = nil
		}
		p.mu.Unlock()
		return
	}
	if next != nil {
		// Before the receiver knows it, so that the change is recognized in any case.
		s.next = &next.load
		s.tell(next.load)
	}
	s.telling = true
	p.mu.Unlock()
	if next != nil {
		err = receiver.SetNext(p.base, next.media) // A canceled request would overlap with others.
	} else {
		err = receiver.ClearNext(p.base)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s.telling = false
	if next != nil || err == nil { // Otherwise, it is tried again with the next look, and not without a pause.
		signal(s.kick) // Something else can be wanted by now.
	}
	if s.ready != mark {
		return
	}
	s.ready = nil
	switch {
	case err != nil:
		p.log.Debug("the receiver took no next song", "stream", s.id, "error", err)
		s.noNext = mark.load.Entry
	case next == nil:
		s.next = nil
	}
	p.save(s, false)
}

// checkFormat starts the song again if the zones that hear it now need another format. mu is held.
func (p *Player) checkFormat(s *stream) {
	s.ready = nil // It was meant for the zones before.
	if s.next != nil {
		s.next = &load{Entry: "outdated", Tag: s.next.Tag, URL: s.next.URL}
	}
	if s.queue == nil {
		return
	}
	q, playing := s.order(s.queue.current(), s.now.Start, s.now.Tag), s.now
	p.goRun(func(context.Context) {
		again, err := p.prepare(s.ctx, q) //nolint:contextcheck // It ends with the stream.
		if err != nil {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if s.now.Tag == playing.Tag && s.done == s.goal && s.goal.playing && again.load.Format != playing.Format {
			s.rest(p.now(), p.speed, model.StateLoading)
			s.restart()
			s.change(errChanged)
		}
	})
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}
