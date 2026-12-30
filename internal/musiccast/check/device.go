package check

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const searchTime = 3 * time.Second

// device is a receiver under test.
type device struct {
	upnp.Device
	// label tells receivers apart without naming them.
	label     string
	info      *yxc.DeviceInfo
	features  *yxc.Features
	client    *yxc.Client
	transport *upnp.Transport

	// before is what restore goes back to.
	before map[string]*yxc.ZoneStatus
	// limits are Target.Limits.
	limits map[string]int
	party  bool
	// played is true once the receiver was given test music.
	played bool
}

func zoneName(id string) string {
	if number, ok := strings.CutPrefix(id, "zone"); ok {
		return "Zone " + number
	}
	return "Main"
}

func (d *device) describe(verbose bool) string {
	var zones []string
	for _, z := range d.features.Zones {
		zones = append(zones, zoneName(z.ID))
	}
	out := fmt.Sprintf("%s, firmware %.2f, API %.2f, network module %s: %s", d.label, d.info.Firmware,
		d.info.APIVersion, strings.TrimSpace(d.info.NetModuleVersion), strings.Join(zones, ", "))
	if verbose {
		out += fmt.Sprintf(" (%q at %s, ID %s)", d.Name, d.Address(), d.info.DeviceID)
	}
	return out
}

func (c *checker) findReceivers(ctx context.Context) error {
	c.printf("Looking for receivers…\n")
	found, err := c.locate(ctx)
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for _, f := range found {
		d, err := c.identify(ctx, f)
		if err != nil {
			return err
		}
		if ids[d.info.DeviceID] {
			continue // Two of the given hosts lead to the same receiver.
		}
		ids[d.info.DeviceID] = true
		d.label = c.label(d.info.Model)
		c.devices = append(c.devices, d)
		c.report.receivers = append(c.report.receivers, d.describe(c.options.Verbose))
	}
	return nil
}

// identify asks a receiver what it is and what it can do.
func (c *checker) identify(ctx context.Context, f upnp.Device) (*device, error) {
	d := &device{
		Device:    f,
		client:    yxc.New(f.Address(), yxc.WithEventPort(c.events.port)),
		transport: upnp.NewTransport(f.AVTransport),
	}
	var err error
	if d.info, err = d.client.GetDeviceInfo(ctx); err != nil {
		return nil, fmt.Errorf("identify a receiver: %w", err)
	}
	if d.features, err = d.client.GetFeatures(ctx); err != nil {
		return nil, fmt.Errorf("read what %s can do: %w", d.info.Model, err)
	}
	return d, nil
}

func (c *checker) locate(ctx context.Context) ([]upnp.Device, error) {
	finder := upnp.NewFinder(c.options.Log)
	if len(c.options.Hosts) == 0 {
		found, err := finder.Search(ctx, searchTime)
		if err == nil && len(found) == 0 {
			err = errors.New("no receivers found. Turn them on, or give their addresses with --host")
		}
		return found, err
	}
	var found []upnp.Device
	for _, host := range c.options.Hosts {
		d, err := finder.Describe(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("look at %s: %w", host, err)
		}
		found = append(found, d)
	}
	return found, nil
}

// zoneWith returns the first zone that ok accepts and whose volume can be set.
func (d *device) zoneWith(ok func(*yxc.ZoneFeatures) bool) (string, bool) {
	for i := range d.features.Zones {
		z := &d.features.Zones[i]
		if z.HasFunc(yxc.FuncVolume) && ok(z) {
			return z.ID, true
		}
	}
	return "", false
}

// save remembers what restore goes back to. linked says why a linked receiver is left out.
func (d *device) save(ctx context.Context, linked string) error {
	group, err := d.client.GetDistributionInfo(ctx)
	if err != nil {
		return err
	}
	if group.InGroup() {
		return skipError(linked)
	}
	if d.party, err = d.partyMode(ctx); err != nil {
		return err
	}
	d.before = map[string]*yxc.ZoneStatus{}
	for _, z := range d.features.Zones {
		if d.before[z.ID], err = d.client.GetStatus(ctx, z.ID); err != nil {
			return err
		}
		if d.party && z.ID != yxc.ZoneMain {
			// In party mode, zones report Main's input, which they may not even have. quiet finds out their
			// own.
			d.before[z.ID].Input = ""
		}
	}
	return nil
}

func (d *device) partyMode(ctx context.Context) (bool, error) {
	status, err := d.client.GetFuncStatus(ctx)
	if err != nil {
		return false, err
	}
	return status.PartyMode != nil && *status.PartyMode, nil
}

// quiet turns off what would play the test sounds along with Main, at its own volume.
func (c *checker) quiet(ctx context.Context, d *device) error {
	if d.party {
		if err := c.endParty(ctx, d); err != nil {
			return err
		}
	}
	for _, z := range d.features.Zones {
		was := d.before[z.ID]
		follows := d.features.IsNetUSB(was.Input) || was.Input == yxc.InputMainSync
		if z.ID == yxc.ZoneMain || !was.IsOn() || !follows {
			continue
		}
		if err := c.setPower(ctx, d, z.ID, false); err != nil {
			return err
		}
	}
	return nil
}

// endParty ends the party mode that was on before the test, and notes the inputs that show up then.
func (c *checker) endParty(ctx context.Context, d *device) error {
	if err := c.setParty(ctx, d, false); err != nil {
		return err
	}
	for id, was := range d.before {
		if id == yxc.ZoneMain {
			continue
		}
		status, err := d.client.GetStatus(ctx, id)
		if err != nil {
			return err
		}
		was.Input = status.Input
	}
	return c.observer.Saved(c.saved(d))
}

func (c *checker) setParty(ctx context.Context, d *device, on bool) error {
	if err := d.client.SetPartyMode(ctx, on); err != nil {
		return during("change party mode", err)
	}
	return during("change party mode", c.await(ctx, c.pace.react, func(ctx context.Context) (bool, error) {
		now, err := d.partyMode(ctx)
		return now == on, err
	}))
}

func (c *checker) setPower(ctx context.Context, d *device, zone string, on bool) error {
	what := "turn " + zoneName(zone) + " off"
	if on {
		what = "turn " + zoneName(zone) + " on"
	}
	if err := d.client.SetPower(ctx, zone, on); err != nil {
		return during(what, err)
	}
	return during(what, c.awaitZone(ctx, d, zone, c.pace.wake, func(s *yxc.ZoneStatus) bool { return s.IsOn() == on }))
}

func (c *checker) awaitZone(ctx context.Context, d *device, zone string, limit time.Duration, ok func(*yxc.ZoneStatus) bool) error {
	return c.await(ctx, limit, func(ctx context.Context) (bool, error) {
		status, err := d.client.GetStatus(ctx, zone)
		return err == nil && ok(status), err
	})
}

// prepare turns a zone on, makes sure that it is quiet, and then selects the input. An empty input
// leaves the current one.
func (c *checker) prepare(ctx context.Context, d *device, zone, input string) error {
	status, err := d.client.GetStatus(ctx, zone)
	if err != nil {
		return err
	}
	if !status.IsOn() {
		if err := c.setPower(ctx, d, zone, true); err != nil {
			return err
		}
	}
	if err := c.setVolume(ctx, d, zone, c.testVolume(d, zone)); err != nil {
		return err
	}
	if input != "" {
		if err := c.setInput(ctx, d, zone, input); err != nil {
			return err
		}
	}
	return c.setMute(ctx, d, zone, false)
}

// testVolume returns the raw volume for the tests.
func (c *checker) testVolume(d *device, zone string) int {
	features, _ := d.features.Zone(zone)
	limits, _ := features.Range(yxc.FuncVolume)
	percent := c.options.Volume
	if limit, ok := d.limits[zone]; ok {
		percent = min(percent, limit)
	}
	volume := int(limits.Min + (limits.Max-limits.Min)*float64(percent)/100)
	if limit := d.before[zone].MaxVolume; limit != nil {
		volume = min(volume, *limit)
	}
	return volume
}

// setVolume waits until the receiver confirms the volume, so that nothing plays too loud.
func (c *checker) setVolume(ctx context.Context, d *device, zone string, volume int) error {
	what := "set the volume of " + zoneName(zone)
	if err := d.client.SetVolume(ctx, zone, volume); err != nil {
		return during(what, err)
	}
	return during(what, c.awaitZone(ctx, d, zone, c.pace.react, func(s *yxc.ZoneStatus) bool {
		return s.Volume != nil && *s.Volume == volume
	}))
}

func (c *checker) setMute(ctx context.Context, d *device, zone string, on bool) error {
	return during("change mute in "+zoneName(zone), d.client.SetMute(ctx, zone, on))
}

func (c *checker) setInput(ctx context.Context, d *device, zone, input string) error {
	what := "select the input " + input + " in " + zoneName(zone)
	if err := d.client.SetInput(ctx, zone, input, yxc.ModeNoAutoplay); err != nil {
		return during(what, err)
	}
	return during(what, c.awaitZone(ctx, d, zone, c.pace.react, func(s *yxc.ZoneStatus) bool { return s.Input == input }))
}

// silence stops the test music. A receiver that plays nothing may refuse, so only the music counts.
func (c *checker) silence(ctx context.Context, d *device) {
	if err := d.transport.Stop(ctx); err != nil {
		c.options.Log.Debug("stopping the test music failed", "receiver", d.label, "error", err)
	}
}

// stopMusic stops the test music and waits until the receiver confirms it.
func (c *checker) stopMusic(ctx context.Context, d *device) error {
	if !d.played {
		return nil
	}
	return c.await(ctx, c.pace.react, func(ctx context.Context) (bool, error) {
		c.silence(ctx, d)
		plays, err := c.testMusicPlays(ctx, d)
		return !plays, err
	})
}

// testMusicPlays reports whether test music can be heard or is about to be, also that of a linked receiver.
func (c *checker) testMusicPlays(ctx context.Context, d *device) (bool, error) {
	if !d.played {
		return false, nil
	}
	now, err := d.playing(ctx)
	if err != nil {
		return true, err
	}
	switch now.input {
	case yxc.InputServer:
		return now.state == upnp.StatePlaying || now.state == upnp.StateTransitioning, nil
	case yxc.InputMCLink:
		group, err := d.client.GetDistributionInfo(ctx)
		return err != nil || group.InGroup(), err
	default:
		return false, nil // The one network player is busy with something else.
	}
}

// confirmSilence returns an error unless it is certain that the test music is over.
func (c *checker) confirmSilence(ctx context.Context, d *device) error {
	plays, err := c.testMusicPlays(ctx, d)
	if plays && err == nil {
		err = problem{text: "it may still play"}
	}
	return during("stop the test music", err)
}

// restore puts everything back the way save found it, even after half a test.
func (c *checker) restore(ctx context.Context, d *device) error {
	c.silence(ctx, d)
	problems := []error{during("unlink", c.leaveGroup(ctx, d))}
	// Only now, because a linked receiver plays the music of the other one.
	if err := c.stopMusic(ctx, d); err != nil {
		// Another input can still end it. confirmSilence finds out.
		c.options.Log.Debug("the test music goes on", "receiver", d.label, "error", err)
	}
	party, err := d.partyMode(ctx)
	if err == nil && party {
		// In party mode, zones refuse to change their input.
		err = c.setParty(ctx, d, false)
	}
	problems = append(problems, err)
	for _, zone := range d.restoreOrder() {
		problems = append(problems, c.restoreZone(ctx, d, zone))
	}
	if d.party {
		problems = append(problems, c.resumeParty(ctx, d)...)
	}
	for _, zone := range d.restoreOrder() {
		status, err := d.client.GetStatus(ctx, zone)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if d.party && zone != yxc.ZoneMain {
			status.Input = d.before[zone].Input // It reports Main's input again.
		}
		if !sameZone(status, d.before[zone]) {
			problems = append(problems, problem{text: zoneName(zone) + " isn't as before. Check its power, input, and volume"})
		}
	}
	// It counts even if no volume had to change.
	problems = slices.Insert(problems, 0, c.confirmSilence(ctx, d))
	// One line has room for one reason. The first is the most likely cause of the others.
	for _, p := range problems {
		if p != nil {
			return p
		}
	}
	return nil
}

// resumeParty starts party mode again. That turns zones on, so those that were off need another request.
func (c *checker) resumeParty(ctx context.Context, d *device) []error {
	problems := []error{c.setParty(ctx, d, true)}
	for id, was := range d.before {
		if id != yxc.ZoneMain && !was.IsOn() {
			problems = append(problems, c.setPower(ctx, d, id, false))
		}
	}
	return problems
}

// restoreOrder puts zones that were on last. All network inputs change together, and those of zones that
// were on count more.
func (d *device) restoreOrder() []string {
	var zones []string
	for _, z := range d.features.Zones {
		zones = append(zones, z.ID)
	}
	slices.SortStableFunc(zones, func(a, b string) int {
		rank := map[bool]int{false: 0, true: 1}
		return cmp.Compare(rank[d.before[a].IsOn()], rank[d.before[b].IsOn()])
	})
	return zones
}

func (c *checker) restoreZone(ctx context.Context, d *device, zone string) error {
	was := d.before[zone]
	now, err := d.client.GetStatus(ctx, zone)
	if err != nil {
		return err
	}
	if sameZone(now, was) {
		return nil
	}
	// A zone in standby accepts no changes.
	if !now.IsOn() {
		if err := c.setPower(ctx, d, zone, true); err != nil {
			return err
		}
	}
	if was.Input != "" && now.Input != was.Input {
		if err := c.setInput(ctx, d, zone, was.Input); err != nil {
			return err
		}
	}
	if was.Mute != nil {
		if err := c.setMute(ctx, d, zone, *was.Mute); err != nil {
			return err
		}
	}
	var tooLoud error
	if was.Volume != nil && (now.Volume == nil || *was.Volume > *now.Volume) {
		if err := c.confirmSilence(ctx, d); err != nil {
			tooLoud = problem{"the volume of " + zoneName(zone) + " stays low", err}
		}
	}
	if was.Volume != nil && tooLoud == nil {
		if err := c.setVolume(ctx, d, zone, *was.Volume); err != nil {
			return err
		}
	}
	if !was.IsOn() {
		if err := c.setPower(ctx, d, zone, false); err != nil {
			return err
		}
	}
	return tooLoud
}

func sameZone(a, b *yxc.ZoneStatus) bool {
	return a.Power == b.Power && a.Input == b.Input && samePointer(a.Volume, b.Volume) && samePointer(a.Mute, b.Mute)
}

func samePointer[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
