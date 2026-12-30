package check

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	// pauseAfter leaves enough music behind to tell "goes on" from "starts again".
	pauseAfter = 6 * time.Second
	// pauseRoom is how much must be left of a song to pause it and go on.
	pauseRoom = 20 * time.Second
	// seekJump is farther than the music gets by itself while the receiver seeks.
	seekJump = 45 * time.Second
	// seekRoom leaves some music after the jump. It fits a file of a minute.
	seekRoom = seekJump + 10*time.Second
	// rounding is by how much a position may be off.
	rounding = 2 * time.Second
)

// testPlayback tests everything the player needs in one zone. It returns true if music plays at all.
func (c *checker) testPlayback(ctx context.Context, d *device) bool {
	zone, ok := d.zoneWith(func(z *yxc.ZoneFeatures) bool { return z.HasInput(yxc.InputServer) })
	if !ok {
		return false
	}
	name := "Play beeps"
	if c.options.File != "" {
		name = "Play the " + strings.ToUpper(strings.TrimPrefix(filepath.Ext(c.options.File), ".")) + " file"
	}
	var song track
	played := c.test(ctx, about(d), name+" in "+zoneName(zone), func(ctx context.Context) (string, error) {
		var err error
		if song, err = c.music.song(ctx, d.Host); err != nil {
			return "", err
		}
		return c.play(ctx, d, zone, song)
	})
	if !played {
		return false
	}
	c.listen(ctx, about(d), "Hear it", c.words.Hear(d.place(zone), false),
		"the receiver says that it plays, but nobody hears it")
	resumed := c.testPause(ctx, d, zone, song)
	c.test(ctx, about(d), "Seek", func(ctx context.Context) (string, error) {
		if !resumed {
			// Nobody knows what the receiver does now.
			if _, err := c.play(ctx, d, zone, song); err != nil {
				return "", during("start the song again", err)
			}
		}
		return "", c.seek(ctx, d, zone, song)
	})
	c.test(ctx, about(d), "Stop, then start at an offset", func(ctx context.Context) (string, error) {
		part, err := c.music.tone(ctx, d.Host, lowPitch, time.Minute, longTone)
		if err != nil {
			return "", err
		}
		return c.play(ctx, d, zone, part)
	})
	c.test(ctx, about(d), "Go on with the next song by itself", func(ctx context.Context) (string, error) {
		return c.advance(ctx, d, zone)
	})
	return true
}

// testPause returns true if the song plays on after a pause.
func (c *checker) testPause(ctx context.Context, d *device, zone string, song track) bool {
	var at time.Duration
	paused := c.test(ctx, about(d), "Pause", func(ctx context.Context) (_ string, err error) {
		if err := c.keepPlaying(ctx, d, zone, song, pauseRoom); err != nil {
			return "", err
		}
		at, err = c.pauseMusic(ctx, d)
		return "", err
	})
	if !paused {
		return false
	}
	return c.test(ctx, about(d), "Resume", func(ctx context.Context) (string, error) {
		if err := d.transport.Play(ctx); err != nil {
			return "", err
		}
		// A song that starts again gets to the old position, too, so the first positions count. 0 can mean
		// that it still loads.
		restarted := false
		err := c.await(ctx, c.pace.start, func(ctx context.Context) (bool, error) {
			now, err := d.playing(ctx)
			if err != nil || !now.known {
				return false, err
			}
			restarted = now.position > 0 && now.position < at-rounding
			return restarted || now.state == upnp.StatePlaying && now.position > at, nil
		})
		if restarted || errors.Is(err, errTooLong) {
			err = problem{text: "it didn't go on where it was"}
		}
		return "", err
	})
}

// moment is what the network player does right now.
type moment struct {
	state    upnp.TransportState
	uri      string
	title    string
	input    string
	position time.Duration
	// known is false if the receiver doesn't tell the position.
	known bool
	// length is 0 if the receiver doesn't tell it.
	length time.Duration
}

func (d *device) playing(ctx context.Context) (moment, error) {
	info, err := d.transport.GetTransportInfo(ctx)
	if err != nil {
		return moment{}, err
	}
	now := moment{state: info.State}
	where, err := d.transport.GetPositionInfo(ctx)
	if err != nil {
		return moment{}, err
	}
	now.uri, now.length = where.URI, where.Duration
	if where.Position != nil {
		now.position, now.known = *where.Position, true
	}
	player, err := d.client.GetPlayInfo(ctx)
	if err != nil {
		return moment{}, err
	}
	now.title, now.input = player.Track, player.Input
	// Yamaha's own interface is the better known one.
	if position, ok := player.Position(); ok {
		now.position, now.known = position, true
	}
	return now, nil
}

// isOn reports whether the track can be heard. A position of 0 can mean that it still loads.
func (m moment) isOn(t track) bool {
	return m.state == upnp.StatePlaying && (m.uri == t.URL || m.title == t.Title) && (!m.known || m.position > 0)
}

// keepPlaying starts the song again if it doesn't play, or ends too soon. A person can take longer to answer
// than it lasts.
func (c *checker) keepPlaying(ctx context.Context, d *device, zone string, song track, room time.Duration) error {
	now, err := d.playing(ctx)
	if err == nil && now.isOn(song) && (now.length == 0 || now.length-now.position >= room) {
		return nil
	}
	_, err = c.play(ctx, d, zone, song)
	return during("start the song again", err)
}

// play starts a track in a zone and waits for its first second. It tries twice, because receivers can fail
// to play the first music after standby. The report says if that happened.
func (c *checker) play(ctx context.Context, d *device, zone string, t track) (string, error) {
	if d.AVTransport.URL == "" {
		return "", problem{text: "its UPnP service wasn't found. Turn on \"DMC Control\" in the receiver's network menu"}
	}
	if err := c.prepare(ctx, d, zone, yxc.InputServer); err != nil {
		return "", err
	}
	took, err := c.start(ctx, d, t)
	if err == nil {
		return "started after " + seconds(took), nil
	}
	if took, err = c.start(ctx, d, t); err != nil {
		return "", err
	}
	return "started after " + seconds(took) + ", but only on the second try", nil
}

// start returns how long the track took to be heard.
func (c *checker) start(ctx context.Context, d *device, t track) (time.Duration, error) {
	c.silence(ctx, d)
	c.music.forgetFetch(t)
	began := time.Now()
	d.played = true
	if err := d.transport.SetURI(ctx, t.Media); err != nil {
		return 0, during("send the address", err)
	}
	if err := d.transport.Play(ctx); err != nil {
		return 0, during("start", err)
	}
	if err := c.awaitTrack(ctx, d, t, began); err != nil {
		return 0, err
	}
	return time.Since(began), nil
}

func (c *checker) awaitTrack(ctx context.Context, d *device, t track, since time.Time) error {
	err := c.await(ctx, c.pace.start, func(ctx context.Context) (bool, error) {
		now, err := d.playing(ctx)
		return err == nil && now.isOn(t), err
	})
	if !errors.Is(err, errTooLong) {
		return err
	}
	if reason := c.events.playError(d, since); reason != yxc.PlayErrorNone {
		return problem{text: "it didn't start: " + reason.String()}
	}
	if !c.music.wasFetched(t) {
		return problem{text: "the receiver never asked for the music. " + c.words.NeverFetched}
	}
	return problem{text: "the receiver asked for the music, but didn't start it"}
}

// pauseMusic returns where the music stands still.
func (c *checker) pauseMusic(ctx context.Context, d *device) (time.Duration, error) {
	var last moment
	err := c.await(ctx, c.pace.start, func(ctx context.Context) (_ bool, err error) {
		last, err = d.playing(ctx)
		return err == nil && last.known && last.position >= pauseAfter, err
	})
	if err != nil {
		return 0, during("read the position", err)
	}
	if err := d.transport.Pause(ctx); err != nil {
		return 0, err
	}
	var at moment
	err = c.await(ctx, c.pace.react, func(ctx context.Context) (_ bool, err error) {
		at, err = d.playing(ctx)
		return at.state == upnp.StatePaused, err
	})
	if err != nil {
		return 0, err
	}
	if !at.known {
		at.position = last.position
	}
	if err := pause(ctx, c.pace.hold); err != nil {
		return 0, err
	}
	later, err := d.playing(ctx)
	switch {
	case err != nil:
		return 0, err
	case later.state != upnp.StatePaused:
		return 0, problem{text: "it didn't stay paused"}
	case at.known && later.known && later.position > at.position+time.Second:
		return 0, problem{text: "it says that it is paused, but goes on"}
	default:
		return at.position, nil
	}
}

func (c *checker) seek(ctx context.Context, d *device, zone string, song track) error {
	if err := c.keepPlaying(ctx, d, zone, song, seekRoom); err != nil {
		return err
	}
	var from moment
	err := c.await(ctx, c.pace.react, func(ctx context.Context) (_ bool, err error) {
		from, err = d.playing(ctx)
		return err == nil && from.isOn(song) && from.known, err
	})
	if err != nil {
		return during("read the position", err)
	}
	began, target := time.Now(), (from.position + seekJump).Truncate(time.Second)
	if from.length > 0 && target >= from.length-rounding {
		return skipError("the file is too short")
	}
	if err := d.transport.Seek(ctx, target); err != nil {
		return err
	}
	err = c.await(ctx, c.pace.react, func(ctx context.Context) (bool, error) {
		now, err := d.playing(ctx)
		// After a slow answer, the music may have got there by itself.
		jumped := now.position >= target && time.Since(began) < seekJump-rounding
		return err == nil && now.state == upnp.StatePlaying && now.known && jumped, err
	})
	if errors.Is(err, errTooLong) {
		err = problem{text: "the receiver didn't seek"}
	}
	return err
}

// advance plays a short tone, and tells the receiver what comes next while it plays. The next one is the
// person's file, if there is one, so the format changes, too.
func (c *checker) advance(ctx context.Context, d *device, zone string) (string, error) {
	first, err := c.music.tone(ctx, d.Host, lowPitch, 0, c.pace.short)
	if err != nil {
		return "", err
	}
	next, err := c.music.tone(ctx, d.Host, highPitch, 0, longTone)
	if c.options.File != "" {
		next, err = c.music.song(ctx, d.Host)
	}
	if err != nil {
		return "", err
	}
	if _, err := c.play(ctx, d, zone, first); err != nil {
		return "", err
	}
	began := time.Now()
	if err := d.transport.SetNextURI(ctx, next.Media); err != nil {
		return "", during("send the next address", err)
	}
	return "", c.awaitNext(ctx, d, next, began)
}

func (c *checker) awaitNext(ctx context.Context, d *device, next track, since time.Time) error {
	const what = "the next song didn't follow"
	// idle is when the receiver stopped, or zero.
	var idle time.Time
	gaveUp := false
	err := c.await(ctx, c.pace.short+c.pace.start, func(ctx context.Context) (bool, error) {
		now, err := d.playing(ctx)
		if err != nil {
			return false, err
		}
		switch {
		case now.state != upnp.StateStopped && now.state != upnp.StateNoMedia:
			idle = time.Time{}
		case idle.IsZero():
			idle = time.Now()
		}
		// Between two songs, a receiver can seem to be stopped for a moment.
		gaveUp = !idle.IsZero() && time.Since(idle) > c.pace.hold
		return gaveUp || now.isOn(next), nil
	})
	switch {
	case errors.Is(err, errTooLong):
		return problem{text: what}
	case err != nil:
		return during(what, err)
	case !gaveUp:
		return nil
	}
	if reason := c.events.playError(d, since); reason != yxc.PlayErrorNone {
		return problem{text: what + ": " + reason.String()}
	}
	return problem{text: what + ". The receiver stopped"}
}

// testSecondZone checks that music in another zone leaves Main alone, although both share the network
// player.
func (c *checker) testSecondZone(ctx context.Context, d *device) {
	zone, ok := d.zoneWith(func(z *yxc.ZoneFeatures) bool { return z.ID != yxc.ZoneMain && z.HasInput(yxc.InputServer) })
	if !ok {
		return
	}
	c.test(ctx, about(d), "Play in "+zoneName(zone)+" and leave Main alone", func(ctx context.Context) (string, error) {
		c.silence(ctx, d)
		input, ok := d.cableInput()
		if !ok {
			return "", skipError("Main has no audio input to switch to")
		}
		if err := c.prepare(ctx, d, yxc.ZoneMain, input); err != nil {
			return "", err
		}
		t, err := c.music.tone(ctx, d.Host, highPitch, 0, longTone)
		if err != nil {
			return "", err
		}
		detail, err := c.play(ctx, d, zone, t)
		if err != nil {
			return "", err
		}
		if err := pause(ctx, c.pace.hold); err != nil {
			return "", err
		}
		status, err := d.client.GetStatus(ctx, yxc.ZoneMain)
		if err != nil {
			return "", err
		}
		if !status.IsOn() || status.Input != input {
			return "", problem{text: fmt.Sprintf("Main changed from %s to %s (power %s)", input, status.Input, status.Power)}
		}
		return detail, nil
	})
	c.turnOff(ctx, d, zone)
}

// turnOff takes a zone out of the following tests, where it would play along.
func (c *checker) turnOff(ctx context.Context, d *device, zone string) {
	c.silence(ctx, d)
	if err := c.setPower(ctx, d, zone, false); err != nil {
		c.options.Log.Debug("turning off a zone failed", "receiver", d.label, "zone", zone, "error", err)
	}
}

// cableInput returns an input of Main that uses neither the network nor HDMI, which could wake up a TV.
func (d *device) cableInput() (string, bool) {
	main, ok := d.features.Zone(yxc.ZoneMain)
	if !ok {
		return "", false
	}
	for _, kind := range []string{"audio", "aux", "av", "phono"} {
		for _, id := range main.Inputs {
			input, known := d.features.Input(id)
			if known && input.PlayInfoType == yxc.PlayInfoNone && strings.HasPrefix(id, kind) {
				return id, true
			}
		}
	}
	return "", false
}
