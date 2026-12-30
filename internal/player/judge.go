package player

import (
	"time"

	"github.com/ethanpil/yamusi/internal/house"
	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// verdict is what an observation means for a stream.
type verdict int

const (
	// asExpected: nothing plays, and nothing should.
	asExpected verdict = iota
	// unclear: an action changes the receiver right now.
	unclear
	loads
	plays
	// wentOn: the receiver plays the next song by itself.
	wentOn
	// wrongSong: it plays an earlier song or one that was taken off the queue.
	wrongSong
	// ended: the song is over, and nothing follows.
	ended
	// failed: the receiver couldn't play the song.
	failed
	// interrupted: it stopped, but nobody wanted that.
	interrupted
	// halted: someone paused or stopped it with the remote.
	halted
	// resumed: someone let it go on with the remote.
	resumed
	// taken: someone else's music plays.
	taken
	// left: no zone hears the player anymore.
	left
	offline
)

// report is the state of the player in one word. What the receiver says about music that was sent to it counts more.
func report(o house.Observation) model.PlayState {
	switch o.Transport {
	case upnp.StatePlaying:
		return model.StatePlaying
	case upnp.StateTransitioning:
		return model.StateLoading
	case upnp.StatePaused:
		return model.StatePaused
	case upnp.StateStopped, upnp.StateNoMedia:
		return model.StateStopped
	}
	return o.State
}

// nearEnd is how far before its end a song can stop and still count as over. Files often claim a slightly wrong length,
// and receivers report whole seconds.
func nearEnd(length time.Duration) time.Duration {
	return min(3*time.Second+length/100, length/3)
}

// judge compares what the receiver does with what it should do. The stream must have been started or paused before the
// observation.
func (s *stream) judge(o house.Observation, speed float64, p pace) verdict {
	switch {
	case o.Changing:
		return unclear
	case !o.Online:
		return offline
	case o.Input != yxc.InputServer || len(o.ZoneIDs) == 0:
		return left
	}
	state := report(o)
	active := state == model.StatePlaying || state == model.StateLoading
	if o.URL != "" && !s.knows(o.URL) {
		switch {
		case s.untold():
			return asExpected // It is from before this stream.
		case active, s.goal.playing && s.done.load > 0:
			return taken
		}
		return asExpected // It can still be replaced when the music goes on. Silent receivers keep their last address.
	}
	switch {
	case o.URL == "" || s.now.matches(o.URL):
	case s.next != nil && s.next.matches(o.URL):
		return wentOn
	case active:
		return wrongSong
	}
	if !s.goal.playing {
		if state == model.StatePlaying {
			return resumed
		}
		return asExpected
	}
	switch state {
	case model.StatePlaying:
		if s.overdue(o.At, speed) > time.Duration(float64(p.late)*speed) {
			return ended
		}
		return plays
	case model.StateLoading:
		return loads
	case model.StatePaused:
		return halted
	}
	switch {
	case s.length > 0 && s.status == model.StatePlaying && s.position(o.At, speed) >= s.length-nearEnd(s.length):
		return ended
	case s.disturbed || s.busy > 0:
		return interrupted
	case s.delivered && s.tooShort(o.At, speed):
		return ended // The error can be from the song before.
	case o.Error != "", s.brokeOff:
		return failed
	case s.status == model.StateLoading:
		if s.tooShort(o.At, speed) {
			return ended
		}
		return failed
	}
	return halted
}

// tooShort reports whether a song that nobody ever saw playing can have ended already.
func (s *stream) tooShort(now time.Time, speed float64) bool {
	rest := s.length - s.pos
	return s.length > 0 && rest < 5*time.Second && float64(now.Sub(s.began))*speed >= float64(rest)
}
