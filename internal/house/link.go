package house

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// maxClientChanges is how many clients one setServerInfo request may name.
const maxClientChanges = 9

const textNoLink = "couldn't be linked"

// joining is a client on its way into a group.
type joining struct {
	*device
	address string
	zones   []string
	// followers are zones of the same receiver that hear it through Main.
	followers []string
}

// link adds clients to the group of a leader, or starts one, and waits until it works.
func (r *runner) link(ctx context.Context, s step) {
	leader, err := r.h.find(s.receiver)
	if err != nil {
		return
	}
	var clients []joining
	for _, j := range s.joins {
		if d, err := r.h.find(j.receiver); err == nil {
			zones := slices.DeleteFunc(r.fine(d, j.zones), func(key string) bool { return r.takenNow(ctx, d, key) })
			w := r.h.snapshot() // The look at a zone that follows Main can show that somebody just switched Main.
			zones = slices.DeleteFunc(zones, func(key string) bool { return r.takenIn(w, d.id+"."+key) })
			if len(zones) > 0 {
				clients = append(clients, joining{d, strings.Join(r.addresses([]string{d.id}), ""), zones, j.followers})
			}
		}
	}
	if len(r.fine(leader, s.zones)) == 0 || len(clients) == 0 || r.takenNow(ctx, leader, s.zones[0]) {
		return // Nothing to follow, or nobody to follow it.
	}
	group := r.groupOf(leader)
	r.h.remember(ctx, func(m *memory) { m.Groups = add(m.Groups, group) })
	clients = r.follow(ctx, leader, group, clients)
	if len(clients) == 0 {
		return
	}
	// A group can fall apart while it is built. A second attempt often works.
	for attempt := range 2 {
		if err = r.lead(ctx, leader, group, s.zones[0], clients); err == nil {
			err = r.awaitGroup(ctx, leader, clients)
		}
		if err == nil || attempt == 1 {
			break
		}
		r.h.log.Info("linking failed, trying again", "leader", leader.id, "error", err)
	}
	if err != nil {
		r.giveUp(ctx, leader, s.zones[0], clients, err)
	}
}

// groupOf returns the ID of the group that a receiver leads, or a new one.
func (r *runner) groupOf(leader *device) string {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	if dist := leader.live.dist; dist != nil && dist.Role() == yxc.RoleServer {
		return strings.ToUpper(dist.GroupID)
	}
	return yxc.NewGroupID()
}

// follow prepares the clients, and returns those that took it.
func (r *runner) follow(ctx context.Context, leader *device, group string, clients []joining) []joining {
	r.h.mu.Lock()
	info := yxc.ClientInfo{GroupID: group, ServerIP: leader.ip}
	r.h.mu.Unlock()
	errs := make([]error, len(clients))
	var running sync.WaitGroup
	for i, c := range clients {
		running.Go(func() {
			info := info
			info.Zones = c.zones
			errs[i] = r.h.insist(ctx, r.h.pace.react, func() error {
				return r.h.request(ctx, c.device, func(ctx context.Context, y *yxc.Client) error { return y.SetClientInfo(ctx, info) })
			})
			for _, key := range c.zones {
				if errs[i] == nil {
					errs[i] = r.input(ctx, c.device, key, yxc.InputMCLink, true)
				}
			}
		})
	}
	running.Wait()
	var ready []joining
	for i, c := range clients {
		if errs[i] != nil {
			r.giveUpClient(ctx, c, errs[i])
			continue
		}
		ready = append(ready, c)
	}
	return ready
}

// lead tells the leader about its clients.
func (r *runner) lead(ctx context.Context, leader *device, group, zone string, clients []joining) error {
	linked := r.h.snapshot().linked()
	var ips []string
	for _, c := range clients {
		ips = append(ips, c.address)
	}
	for some := range slices.Chunk(ips, maxClientChanges) {
		info := yxc.ServerInfo{GroupID: group, Zone: zone, Change: yxc.AddClients, Clients: some}
		if err := r.distribute(ctx, leader, func(ctx context.Context, c *yxc.Client) error { return c.SetServerInfo(ctx, info) }); err != nil {
			return err
		}
	}
	return r.distribute(ctx, leader, func(ctx context.Context, c *yxc.Client) error { return c.StartDistribution(ctx, linked) })
}

// distribute sends a request about links, which receivers refuse while they build or end a group.
func (r *runner) distribute(ctx context.Context, d *device, send func(context.Context, *yxc.Client) error) error {
	return r.h.insist(ctx, r.h.pace.react, func() error { return r.h.request(ctx, d, send) })
}

// awaitGroup waits until the group works. If that takes too long, the clients count as late.
func (r *runner) awaitGroup(ctx context.Context, leader *device, clients []joining) error {
	begin := r.h.now()
	for {
		dist, err := ask(ctx, r.h, leader, (*yxc.Client).GetDistributionInfo)
		switch {
		case err != nil && !errors.Is(err, yxc.ErrUnreachable):
			return err
		case err == nil && !dist.InGroup():
			return errors.New("the group fell apart")
		case err == nil && dist.Status == yxc.LinkWorking:
			r.h.keepLink(leader, dist)
			for _, c := range clients {
				if !lists(dist, c.address) {
					r.giveUpClient(ctx, c, errors.New("the leader dropped it"))
				}
			}
			return nil
		}
		// A newer action, or a caller that left, ends the wait, but not the group.
		late := r.h.now().Sub(begin) > r.h.pace.link
		select {
		case <-r.rush:
			late = true
		case <-r.ctx.Done():
			late = true
		default:
		}
		if late {
			r.mu.Lock()
			defer r.mu.Unlock()
			for _, c := range clients {
				for _, key := range c.zones {
					r.late = append(r.late, c.id+"."+key)
				}
			}
			return nil
		}
		if err := pause(ctx, r.h.pace.step); err != nil {
			return err
		}
	}
}

func lists(dist *yxc.DistributionInfo, ip string) bool {
	for _, c := range dist.Clients {
		if c.IPAddress == ip {
			return true
		}
	}
	return false
}

func (h *House) keepLink(d *device, dist *yxc.DistributionInfo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	d.live.dist = dist
	h.changed()
}

// giveUp leaves nothing of a group that couldn't be built. Clients that were linked before stay. If somebody took the leader,
// the clients aren't to blame, and wait for another one.
func (r *runner) giveUp(ctx context.Context, leader *device, zone string, clients []joining, err error) {
	r.h.log.Warn("couldn't link receivers", "leader", leader.id, "error", err)
	r.h.mu.Lock()
	before := leader.live.dist
	r.h.mu.Unlock()
	var leaves []string
	taken := r.takenNow(ctx, leader, zone)
	for _, c := range clients {
		if !taken {
			r.giveUpClient(ctx, c, err)
		} else {
			r.clearClient(ctx, c.device)
		}
		leaves = append(leaves, c.id)
	}
	r.leaderDrops(ctx, leader, r.addresses(leaves), before == nil || before.Role() != yxc.RoleServer)
}

// giveUpClient takes a client out. Its zones get their earlier inputs back, except that those which yamusi woke are turned
// off, because the input could make a sound, such as that of the TV.
func (r *runner) giveUpClient(ctx context.Context, c joining, err error) {
	zones := slices.Concat(c.zones, c.followers)
	for _, key := range zones {
		r.fail(c.device, key, err, textNoLink)
	}
	if errors.Is(err, yxc.ErrUnreachable) {
		return
	}
	r.clearClient(ctx, c.device)
	w := r.h.snapshot()
	for _, key := range zones {
		_, z := w.zone(c.id + "." + key)
		switch {
		case z == nil || !z.on:
		case z.woken && r.takenNow(ctx, c.device, key):
			// Somebody wants it on.
		case z.woken:
			r.allow(z.id, "")
			if err := r.h.setPower(ctx, c.device, key, false); err != nil {
				r.h.log.Warn("couldn't turn a zone off again", "receiver", c.id, "zone", key, "error", err)
			}
		case z.input == yxc.InputMCLink && z.home() != "":
			r.allow(z.id, z.home())
			if err := r.input(ctx, c.device, key, z.home(), true); err != nil {
				r.h.log.Warn("couldn't give a zone its input back", "receiver", c.id, "zone", key, "error", err)
			}
		}
	}
}

// sendHome is giveUpClient for zones whose music can't go on. before is how they were. Those that yamusi woke count as that
// again, also if they were about to play by themselves.
func (r *runner) sendHome(ctx context.Context, before *world, zones []string) {
	for _, owner := range before.receivers {
		d, err := r.h.find(owner.id)
		keys := owner.keys(zones)
		if err != nil || len(keys) == 0 {
			continue
		}
		r.h.remember(ctx, func(m *memory) {
			for _, key := range keys {
				if z := owner.zone(key); z.woken {
					m.Woken = add(m.Woken, z.id)
				}
			}
		})
		r.giveUpClient(ctx, joining{device: d, zones: keys}, errNoWay)
	}
}

func (r *runner) answers(d *device) bool {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	return d.online && !slices.Contains(r.silent, d.id)
}

func (r *runner) clearClient(ctx context.Context, d *device) {
	err := r.distribute(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.ClearClientInfo(ctx) })
	if err != nil {
		r.h.log.Warn("couldn't take a receiver out of a group", "receiver", d.id, "error", err)
	}
}

func (r *runner) addresses(receivers []string) []string {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()
	var ips []string
	for _, d := range r.h.devices {
		if slices.Contains(receivers, d.id) {
			ips = append(ips, d.ip)
		}
	}
	return ips
}

// unlink clears both sides. A client that doesn't answer isn't waited for: tidy looks after it when it is back.
func (r *runner) unlink(ctx context.Context, s step) {
	var running sync.WaitGroup
	for _, id := range s.leaves {
		d, err := r.h.find(id)
		if err != nil || !r.answers(d) {
			continue
		}
		running.Go(func() { r.clearClient(ctx, d) })
	}
	running.Wait()
	leader, err := r.h.find(s.receiver)
	if err != nil {
		return
	}
	r.leaderDrops(ctx, leader, append(r.addresses(s.leaves), s.strangers...), s.end)
}

// leaderDrops removes clients from their leader, and ends the group if none is left.
func (r *runner) leaderDrops(ctx context.Context, leader *device, ips []string, end bool) {
	if !r.answers(leader) {
		return
	}
	r.h.mu.Lock()
	dist := leader.live.dist
	r.h.mu.Unlock()
	var err error
	if end {
		err = r.endGroup(ctx, leader)
	} else if dist != nil {
		linked := r.h.snapshot().linked()
		for some := range slices.Chunk(ips, maxClientChanges) {
			info := yxc.ServerInfo{GroupID: dist.GroupID, Change: yxc.RemoveClients, Clients: some, Zone: dist.ServerZone}
			err = errors.Join(err, r.distribute(ctx, leader, func(ctx context.Context, c *yxc.Client) error { return c.SetServerInfo(ctx, info) }))
		}
		if err == nil {
			err = r.distribute(ctx, leader, func(ctx context.Context, c *yxc.Client) error { return c.StartDistribution(ctx, linked) })
		}
	}
	if err != nil {
		r.h.log.Warn("couldn't take receivers out of a group", "leader", leader.id, "error", err)
	}
	if after, err := ask(ctx, r.h, leader, (*yxc.Client).GetDistributionInfo); err == nil {
		r.h.keepLink(leader, after)
		if dist != nil && !after.InGroup() {
			r.h.remember(ctx, func(m *memory) { m.Groups = remove(m.Groups, strings.ToUpper(dist.GroupID)) })
		}
	}
}

// endGroup dissolves the group of a leader.
func (r *runner) endGroup(ctx context.Context, d *device) error {
	return r.h.insist(ctx, r.h.pace.react, func() error {
		err := r.h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.StopDistribution(ctx) })
		if code := yxc.ErrorCode(err); err != nil && (code == 0 || code == yxc.CodeLinking || code == yxc.CodeUnlinking) {
			return err
		}
		// A group that never worked can't be stopped, but still has to be cleared.
		return r.h.request(ctx, d, func(ctx context.Context, c *yxc.Client) error { return c.ClearServerInfo(ctx) })
	})
}
