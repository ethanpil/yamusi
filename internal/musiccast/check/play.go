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
	// seekTarget is farther than the music gets by itself until then.
	seekTarget = 45 * time.Second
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
	played := c.test(ctx, d.label, name+" in "+zoneName(zone), func(ctx context.Context) (string, error) {
		song, err := c.music.song(ctx, d.Host)
		if err != nil {
			return "", err
		}
		return c.play(ctx, d, zone, song)
	})
	if !played {
		return false
	}
	c.listen(ctx, d.label, "Hear it", "Do you hear it, quietly, in "+zoneName(zone)+" of "+d.label+"?",
		"the receiver says that it plays, but nobody hears it")
	c.testPause(ctx, d)
	c.test(ctx, d.label, "Seek", func(ctx context.Context) (string, error) { return c.seek(ctx, d) })
	c.test(ctx, d.label, "Stop, then start at an offset", func(ctx context.Context) (string, error) {
		part, err := c.music.tone(ctx, d.Host, lowPitch, time.Minute, longTone)
		if err != nil {
			return "", err
		}
		return c.play(ctx, d, zone, part)
	})
	c.test(ctx, d.label, "Go on with the next song by itself", func(ctx context.Context) (string, error) {
		return c.advance(ctx, d, zone)
	})
	return true
}

func (c *checker) testPause(ctx context.Context, d *device) {
	var at time.Duration
	paused := c.test(ctx, d.label, "Pause", func(ctx context.Context) (_ string, err error) {
		at, err = c.pauseMusic(ctx, d)
		return "", err
	})
	if !paused {
		return
	}
	c.test(ctx, d.label, "Resume", func(ctx context.Context) (string, error) {
		if err := d.transport.Play(ctx); err != nil {
			return "", err
		}
		err := c.await(ctx, c.pace.start, func(ctx context.Context) (bool, error) {
			now, err := d.playing(ctx)
			return err == nil && now.state == upnp.StatePlaying && now.known && now.position > at, err
		})
		if errors.Is(err, errTooLong) {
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
	position time.Duration
	// known is false if the receiver doesn't tell the position.
	known bool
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
	now.uri = where.URI
	if where.Position != nil {
		now.position, now.known = *where.Position, true
	}
	player, err := d.client.GetPlayInfo(ctx)
	if err != nil {
		return moment{}, err
	}
	now.title = player.Track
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
		return problem{text: "the receiver never asked for the music. Check this computer's firewall and --listen"}
	}
	return problem{text: "the receiver asked for the music, but didn't start it"}
}

// pauseMusic returns where the music stands still.
func (c *checker) pauseMusic(ctx context.Context, d *device) (time.Duration, error) {
	err := c.await(ctx, c.pace.start, func(ctx context.Context) (bool, error) {
		now, err := d.playing(ctx)
		return err == nil && now.known && now.position >= pauseAfter, err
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
	if err := pause(ctx, c.pace.hold); err != nil {
		return 0, err
	}
	later, err := d.playing(ctx)
	switch {
	case err != nil:
		return 0, err
	case later.state != upnp.StatePaused:
		return 0, problem{text: "it didn't stay paused"}
	case later.known && later.position > at.position+time.Second:
		return 0, problem{text: "it says that it is paused, but goes on"}
	default:
		return at.position, nil
	}
}

func (c *checker) seek(ctx context.Context, d *device) (string, error) {
	if err := d.transport.Seek(ctx, seekTarget); err != nil {
		return "", err
	}
	return "", c.await(ctx, c.pace.react, func(ctx context.Context) (bool, error) {
		now, err := d.playing(ctx)
		return err == nil && now.state == upnp.StatePlaying && now.known && now.position >= seekTarget, err
	})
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
	c.test(ctx, d.label, "Play in "+zoneName(zone)+" and leave Main alone", func(ctx context.Context) (string, error) {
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
