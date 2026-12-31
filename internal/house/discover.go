package house

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
	"github.com/ethanpil/yamusi/internal/store"
)

// searchTime is how long a search collects answers.
const searchTime = 3 * time.Second

// errOtherReceiver means that another receiver answers at the address.
var errOtherReceiver = errors.New("another receiver has this address")

// discover starts everything that finds receivers.
func (h *House) discover() {
	// People listed them in the order that they want to see, so each waits until those before it were tried once.
	before := make(chan struct{})
	close(before)
	for _, host := range h.options.Receivers {
		turn, tried := before, make(chan struct{})
		h.goRun(func(ctx context.Context) { h.addFixed(ctx, host, turn, tried) })
		before = tried
	}
	if !h.options.Discovery {
		return
	}
	found := func(ctx context.Context) func(upnp.Device) {
		return func(device upnp.Device) {
			// Reading a new receiver takes a while, and other announcements shouldn't wait.
			h.goRun(func(context.Context) { h.adoptFound(ctx, device) })
		}
	}
	h.goRun(func(ctx context.Context) {
		for h.awaitOpen(ctx) == nil {
			open, stop := h.whileOpen(ctx)
			err := h.finder.Watch(open, found(ctx))
			interrupted := open.Err() != nil
			stop()
			if interrupted {
				continue
			}
			if err != nil {
				h.log.Debug("can't listen for receivers that come and go", "error", err)
			}
			if pause(ctx, h.pace.search) != nil {
				return
			}
		}
	})
	h.goRun(func(ctx context.Context) {
		for h.awaitOpen(ctx) == nil {
			open, stop := h.whileOpen(ctx)
			devices, err := h.finder.Search(open, searchTime)
			interrupted := open.Err() != nil
			stop()
			if interrupted {
				continue
			}
			if err != nil {
				h.log.Debug("the search for receivers failed", "error", err)
			}
			for _, device := range devices {
				found(ctx)(device)
			}
			wait := h.pace.searchIdle
			if h.missing() {
				wait = h.pace.search
			}
			if pause(ctx, wait) != nil {
				return
			}
		}
	})
}

// missing reports whether a search could help: a receiver is offline, or none is known.
func (h *House) missing() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.devices) == 0 || slices.ContainsFunc(h.devices, func(d *device) bool { return !d.online })
}

// addFixed adds a receiver from the configuration as soon as it answers. A name may lead to another
// address later, so it keeps looking while the receiver is offline. It adds nothing before turn is closed, and
// closes tried after turn and the first attempt.
func (h *House) addFixed(ctx context.Context, host string, turn <-chan struct{}, tried chan<- struct{}) {
	wait, reported := h.pace.retry, false
	id := ""
	await := func() {
		select {
		case <-turn:
		case <-ctx.Done():
		}
	}
	done := sync.OnceFunc(func() {
		await()
		close(tried)
	})
	defer done()
	add := func() (string, error) {
		if id := h.onlineAt(host); id != "" {
			return id, nil
		}
		found, err := h.describe(ctx, host)
		if err != nil {
			return "", err
		}
		await()
		return h.adopt(ctx, found, bySettings)
	}
	for h.awaitOpen(ctx) == nil {
		online := false
		if d, err := h.find(id); err == nil {
			h.mu.Lock()
			online = d.online
			h.mu.Unlock()
		}
		if !online {
			added, err := add()
			done()
			switch {
			case err == nil && added == "":
				wait = h.pace.retryMax // Somebody removed it.
			case err == nil:
				id, wait, reported = added, h.pace.retry, false
			case ctx.Err() == nil && !reported && !errors.Is(err, ErrTesting):
				h.log.Warn("a receiver from the settings doesn't answer. Yamusi keeps trying", "host", host, "error", err)
				reported = true
			}
		} else {
			wait = h.pace.retryMax
		}
		if pause(ctx, wait) != nil {
			return
		}
		wait = min(2*wait, h.pace.retryMax)
	}
}

// Add adds the receiver at an address or name with an optional port, or finds out that it is known already.
// It also brings back one that was forgotten.
func (h *House) Add(ctx context.Context, host string) (model.Receiver, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return model.Receiver{}, invalid("enter the receiver's address")
	}
	if id := h.onlineAt(host); id != "" {
		return h.Receiver(id)
	}
	found, err := h.describe(ctx, host)
	if err != nil {
		if ctx.Err() != nil {
			return model.Receiver{}, ctx.Err()
		}
		if errors.Is(err, ErrTesting) {
			return model.Receiver{}, err
		}
		h.log.Info("couldn't add a receiver", "host", host, "error", err)
		return model.Receiver{}, invalid("no MusicCast receiver answers there. Check the address and its power")
	}
	id, err := h.adopt(ctx, found, byPerson)
	if err != nil {
		return model.Receiver{}, err
	}
	return h.Receiver(id)
}

func (h *House) adoptFound(ctx context.Context, found upnp.Device) {
	if _, err := h.adopt(ctx, found, bySearch); err != nil && ctx.Err() == nil {
		h.log.Debug("couldn't add a receiver that was found", "host", found.Address(), "error", err)
	}
}

// origin says who named a receiver.
type origin int

const (
	// bySearch adds no receiver that people removed.
	bySearch origin = iota
	// bySettings adds none that people removed since the start.
	bySettings
	byPerson
)

// adopt adds a receiver that was found, or notes its new address. The ID is empty if people don't want it.
func (h *House) adopt(ctx context.Context, found upnp.Device, by origin) (string, error) {
	host := found.Address()
	if id := h.recognize(host, found.AVTransport); id != "" {
		return id, nil
	}
	done, err := h.job()
	if err != nil {
		return "", err
	}
	defer done()
	if err := h.adopting.take(ctx); err != nil {
		return "", err
	}
	defer h.adopting.release()
	ctx, end := h.whole(ctx)
	defer end()
	client := h.newClient(host)
	release, err := h.turnAt(ctx, host)
	if err != nil {
		return "", err
	}
	info, err := client.GetDeviceInfo(ctx)
	release()
	if err != nil {
		return "", fmt.Errorf("ask the receiver who it is: %w", err)
	}
	h.mu.Lock()
	forgotten, removed := slices.Contains(h.memory.Forgotten, info.DeviceID), h.removed[info.DeviceID]
	known := h.moveKnown(info.DeviceID, host)
	if known != nil {
		h.setService(known, found.AVTransport)
	}
	h.mu.Unlock()
	switch {
	case known != nil:
		return known.id, nil
	case forgotten && by == bySearch, removed && by == bySettings:
		return "", nil
	}
	features, err := client.GetFeatures(ctx)
	if err != nil {
		return "", fmt.Errorf("ask the receiver what it can do: %w", err)
	}
	names, err := client.GetNames(ctx)
	if err != nil {
		names = &yxc.Names{}
	}
	err = h.store.SaveReport(ctx, store.ReceiverReport{
		ID: info.DeviceID, Model: info.Model, Host: host, Firmware: firmware(info.Firmware),
		Features: string(features.Raw), Zones: zoneReports(features, names),
	})
	if err != nil {
		return "", err
	}
	if forgotten {
		h.remember(ctx, func(m *memory) {
			m.Forgotten = remove(m.Forgotten, info.DeviceID)
			delete(h.removed, info.DeviceID)
		})
	}
	return info.DeviceID, h.welcome(ctx, info.DeviceID, found.AVTransport)
}

// welcome starts to follow a receiver that was just saved. It waits for the first look at it, so that the
// answer to Add is complete.
func (h *House) welcome(ctx context.Context, id string, service upnp.Service) error {
	saved, err := h.store.Receivers(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(saved, func(r store.Receiver) bool { return r.ID == id })
	if i < 0 {
		return store.ErrNotFound
	}
	d := h.newDevice(saved[i])
	// Until it is in the list, nobody else can use it.
	h.log.Info("found a receiver", "receiver", id, "model", saved[i].Model)
	h.setService(d, service)
	first := h.greet(ctx, d)
	if first == nil {
		first = h.read(ctx, d)
	}
	if first != nil {
		h.log.Debug("a new receiver didn't tell its state", "receiver", id, "error", first)
	}
	h.mu.Lock()
	h.devices = append(h.devices, d)
	h.mu.Unlock()
	h.start(d)
	h.changed()
	return h.reload(ctx)
}

// onlineAt returns the receiver that answers at an address, or "".
func (h *House) onlineAt(host string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, d := range h.devices {
		if d.host == host && d.online && d.transport != nil {
			return d.id
		}
	}
	return ""
}

// turnAt waits for the turn of the receiver that is known at an address, if there is one.
func (h *House) turnAt(ctx context.Context, host string) (release func(), err error) {
	h.mu.Lock()
	var turn token
	for _, d := range h.devices {
		if d.host == host {
			turn = d.turn
		}
	}
	h.mu.Unlock()
	if turn == nil {
		return func() {}, nil
	}
	return turn.release, turn.take(ctx)
}

// describe asks for a receiver's UPnP description.
func (h *House) describe(ctx context.Context, host string) (upnp.Device, error) {
	done, err := h.job()
	if err != nil {
		return upnp.Device{}, err
	}
	defer done()
	release, err := h.turnAt(ctx, host)
	if err != nil {
		return upnp.Device{}, err
	}
	defer release()
	ctx, end := h.whole(ctx)
	defer end()
	return h.finder.Describe(ctx, host)
}

// recognize returns the receiver at an address if nothing about it is new.
func (h *House) recognize(host string, service upnp.Service) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, d := range h.devices {
		if d.host == host {
			if d.online {
				h.setService(d, service)
				return d.id
			}
			signal(d.kick) // It just showed that it is there.
		}
	}
	return ""
}

// moveKnown notes the address of a known receiver, and returns the receiver. It is called with mu held.
func (h *House) moveKnown(id, host string) *device {
	for _, d := range h.devices {
		if d.id != id {
			continue
		}
		if d.host != host {
			h.log.Info("a receiver has a new address", "receiver", id)
			h.setHost(d, host)
			d.saved.Host = host
			d.due.all = true
		}
		signal(d.kick)
		return d
	}
	return nil
}

// Forget removes a receiver with its settings. Discovery ignores it from then on. Add brings it back, and so
// does a restart if it is in the configuration.
func (h *House) Forget(ctx context.Context, id string) error {
	d, err := h.find(id)
	if err != nil {
		return err
	}
	done, err := h.command()
	if err != nil {
		return err
	}
	defer done()
	if err := h.reporting.take(ctx); err != nil {
		return err
	}
	defer h.reporting.release()
	if err := h.store.DeleteReceiver(ctx, id); err != nil {
		return err
	}
	d.cancel()
	h.remember(ctx, func(m *memory) {
		// At the same moment, or a search in between takes it for a new one.
		h.devices = slices.DeleteFunc(h.devices, func(other *device) bool { return other == d })
		h.removed[id] = true
		m.Forgotten = add(m.Forgotten, id)
		m.Party = remove(m.Party, id)
		mine := func(zone string) bool { return strings.HasPrefix(zone, id+".") }
		m.Woken = slices.DeleteFunc(m.Woken, mine)
		for zone := range m.Earlier {
			if mine(zone) {
				delete(m.Earlier, zone)
			}
		}
		for zone := range m.Sleep {
			if mine(zone) {
				delete(m.Sleep, zone)
			}
		}
	})
	h.changed()
	return nil
}

// Search looks for receivers now and adds new ones. It takes a few seconds, and works without Discovery, too.
func (h *House) Search(ctx context.Context) error {
	done, err := h.job()
	if err != nil {
		return err
	}
	whole, end := h.whole(ctx)
	devices, err := h.finder.Search(whole, searchTime)
	end()
	done()
	if err != nil {
		return err
	}
	for _, device := range devices {
		h.adoptFound(ctx, device)
	}
	return ctx.Err()
}

// UpdateReceiver saves the name and icon that people chose. An empty name means the default.
func (h *House) UpdateReceiver(ctx context.Context, id, name, icon string) error {
	if err := h.store.UpdateReceiver(ctx, id, name, icon); err != nil {
		return err
	}
	return h.reload(ctx)
}

// UpdateZone saves the settings of a zone. A lower maximum volume counts from the next change on.
func (h *House) UpdateZone(ctx context.Context, id string, settings store.ZoneSettings) error {
	if err := h.store.UpdateZone(ctx, id, settings); err != nil {
		return err
	}
	return h.reload(ctx)
}
