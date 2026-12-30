package check

import (
	"context"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// testParty sends Main's music to a zone that can't select it, such as Zone 2 of the RX-S602.
func (c *checker) testParty(ctx context.Context, d *device) {
	zone, ok := d.zoneWith(func(z *yxc.ZoneFeatures) bool { return z.ID != yxc.ZoneMain && !z.HasInput(yxc.InputServer) })
	if !ok || !d.features.HasFunc(yxc.FuncPartyMode) {
		return
	}
	name := zoneName(zone)
	following := c.test(ctx, d.label, name+" follows Main (party mode)", func(ctx context.Context) (string, error) {
		return c.startParty(ctx, d, zone)
	})
	if following {
		c.listen(ctx, d.label, "Hear it in "+name, "Do you hear the beeps in "+name+" of "+d.label+"?", "nobody hears it")
		c.testPartyVolume(ctx, d, zone)
		c.testPartyMute(ctx, d, zone)
		c.test(ctx, d.label, "End party mode", func(ctx context.Context) (string, error) {
			if err := c.setParty(ctx, d, false); err != nil {
				return "", err
			}
			status, err := d.client.GetStatus(ctx, zone)
			if err != nil {
				return "", err
			}
			return name + " is on the input " + status.Input, nil
		})
	}
	c.turnOff(ctx, d, zone)
}

func (c *checker) startParty(ctx context.Context, d *device, zone string) (string, error) {
	if takesPart := d.before[zone].PartyEnable; takesPart != nil && !*takesPart {
		return "", skipError("party mode is off for this zone in the receiver's own menu")
	}
	if err := c.prepare(ctx, d, zone, ""); err != nil {
		return "", err
	}
	t, err := c.music.tone(ctx, d.Host, lowPitch, 0, longTone)
	if err != nil {
		return "", err
	}
	if _, err := c.play(ctx, d, yxc.ZoneMain, t); err != nil {
		return "", err
	}
	if err := c.setParty(ctx, d, true); err != nil {
		return "", err
	}
	if err := pause(ctx, c.pace.hold); err != nil {
		return "", err
	}
	now, err := d.playing(ctx)
	if err != nil {
		return "", err
	}
	if !now.isOn(t) {
		return "", problem{text: "the music stopped in Main"}
	}
	status, err := d.client.GetStatus(ctx, zone)
	if err != nil {
		return "", err
	}
	if !status.IsOn() {
		return "", problem{text: "the zone turned off"}
	}
	return "it reports the input " + status.Input, nil
}

func (c *checker) testPartyVolume(ctx context.Context, d *device, zone string) {
	if !d.features.HasFunc(yxc.FuncPartyVolume) {
		return
	}
	c.test(ctx, d.label, "Change the party volume", func(ctx context.Context) (string, error) {
		low := c.testVolume(d, zone)
		for _, step := range []struct {
			up bool
			ok func(volume int) bool
		}{
			{true, func(v int) bool { return v > low }},
			{false, func(v int) bool { return v == low }},
		} {
			if err := d.client.StepPartyVolume(ctx, step.up); err != nil {
				return "", err
			}
			err := c.awaitZone(ctx, d, zone, c.pace.react, func(s *yxc.ZoneStatus) bool { return s.Volume != nil && step.ok(*s.Volume) })
			if err != nil {
				return "", err
			}
		}
		return "", nil
	})
}

func (c *checker) testPartyMute(ctx context.Context, d *device, zone string) {
	if !d.features.HasFunc(yxc.FuncPartyMute) {
		return
	}
	c.test(ctx, d.label, "Mute the party", func(ctx context.Context) (string, error) {
		for _, on := range []bool{true, false} {
			if err := d.client.SetPartyMute(ctx, on); err != nil {
				return "", err
			}
			err := c.awaitZone(ctx, d, zone, c.pace.react, func(s *yxc.ZoneStatus) bool { return s.Mute != nil && *s.Mute == on })
			if err != nil {
				return "", err
			}
		}
		return "", nil
	})
}
