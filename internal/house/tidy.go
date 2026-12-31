package house

import (
	"context"
	"slices"
	"strings"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// tidy looks after links that nobody else looks after. Receivers don't do it: a client that someone switched to another
// source stays in its group, and groups survive a restart of yamusi. It touches only groups that yamusi made.
func (h *House) tidy(ctx context.Context) {
	h.mu.Lock()
	old := slices.Clone(h.memory.Groups)
	h.mu.Unlock()
	begin := h.now()
	suspects, on := map[string]bool{}, map[string]bool{}
	for pause(ctx, h.pace.active) == nil && h.awaitOpen(ctx) == nil {
		h.forgetInputs(ctx)
		h.forgetTimers(ctx, on)
		waited := h.now().Sub(begin) > h.pace.oldGroup
		found := map[string]bool{}
		wrong := func() []step {
			return h.snapshot().loose(h.madeGroup, func(group string) bool { return waited && slices.Contains(old, group) })
		}
		for _, s := range wrong() {
			found[s.key()] = true
			// Only what was wrong twice is wrong. The two sides of a link don't change at the same time.
			if suspects[s.key()] {
				h.tidyUp(ctx, s, wrong)
			}
		}
		suspects = found
		if waited {
			// A group that is in use, or that comes into use, isn't a leftover. One whose leader is away still can be.
			w := h.snapshot()
			old = slices.DeleteFunc(old, w.sounds)
		}
	}
}

// key names the receivers of a step that unlinks.
func (s step) key() string {
	return s.receiver + " " + strings.Join(slices.Concat(s.leaves, s.strangers), " ")
}

func (h *House) madeGroup(group string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.memory.Groups, group)
}

// loose returns the steps that would clean up groups: clients without a zone on the link or without a leader, leaders
// of clients that know nothing of it, and old groups in which nothing plays.
func (w *world) loose(made, old func(group string) bool) []step {
	var steps []step
	for _, r := range w.receivers {
		if !r.online || !made(r.link.group) {
			continue
		}
		switch r.link.role {
		case yxc.RoleClient:
			leader, _ := w.leader(r)
			listens := slices.ContainsFunc(r.zones, func(z zone) bool { return z.input == yxc.InputMCLink })
			missing := slices.ContainsFunc(w.receivers, func(l *receiver) bool { return !l.online })
			switch {
			case leader == nil && !missing:
				steps = append(steps, step{kind: stepUnlink, leaves: []string{r.id}})
			case leader != nil && !listens:
				steps = append(steps, step{
					kind: stepUnlink, receiver: leader.id, leaves: []string{r.id}, end: len(leader.link.clients) == 1,
				})
			}
		case yxc.RoleServer:
			if old(r.link.group) && !w.leads(r) {
				s := step{kind: stepUnlink, receiver: r.id, end: true}
				for _, ip := range r.link.clients {
					if c := w.at(ip); c != nil {
						s.leaves = append(s.leaves, c.id)
					}
				}
				steps = append(steps, s)
				continue
			}
			// Clients that were away forget their group, or were taken out of it without the leader.
			var lost []string
			for _, ip := range r.link.clients {
				if c := w.at(ip); c != nil && c.online && (c.link.role != yxc.RoleClient || !strings.EqualFold(c.link.group, r.link.group)) {
					lost = append(lost, ip)
				}
			}
			if len(lost) > 0 {
				steps = append(steps, step{
					kind: stepUnlink, receiver: r.id, strangers: lost, end: len(lost) == len(r.link.clients),
				})
			}
		}
	}
	return steps
}

// leads reports whether the zone that a leader sends has sound.
func (w *world) leads(r *receiver) bool {
	sent := r.zone(r.link.zone)
	return sent != nil && w.sound(r, sent) != source{}
}

// sounds reports whether a group has sound.
func (w *world) sounds(group string) bool {
	return slices.ContainsFunc(w.receivers, func(r *receiver) bool {
		return r.online && r.link.role == yxc.RoleServer && r.link.group == group && w.leads(r)
	})
}

// tidyUp carries out one step, if nobody else is busy with the receivers, and if it is still wrong.
func (h *House) tidyUp(ctx context.Context, s step, wrong func() []step) {
	a := &action{h: h, ctx: ctx, rush: make(chan struct{}), watch: &watch{}}
	defer a.letGo()
	done, err := h.job()
	if err != nil {
		return
	}
	defer done()
	h.mu.Lock()
	for _, d := range h.devices {
		if !slices.Contains(s.touches(), d.id) {
			continue
		}
		select {
		case d.claim <- struct{}{}:
			d.busy = true
			a.claimed = append(a.claimed, d)
		default:
			h.mu.Unlock()
			return
		}
	}
	h.mu.Unlock()
	// An action can have made a new group in the meantime.
	h.refresh(ctx, a.claimed, 0, h.pace.look)
	if !slices.ContainsFunc(wrong(), func(now step) bool { return now.key() == s.key() }) {
		return
	}
	h.log.Info("cleaning up a group", "leader", s.receiver, "clients", s.leaves)
	a.runner().unlink(ctx, s)
	h.refresh(ctx, a.claimed, 0, h.pace.look)
}

// forgetInputs drops earlier inputs of zones that aren't linked anymore, because someone chose another source. It also
// forgets that yamusi woke a zone if someone did that, or turned the zone off, and that party mode is yamusi's if it is off.
func (h *House) forgetInputs(ctx context.Context) {
	var gone, own, over []string
	h.mu.Lock()
	w := h.world()
	busy := map[string]bool{}
	for _, d := range h.devices {
		busy[d.id] = d.busy
	}
	for id := range h.memory.Earlier {
		if r, z := w.zone(id); z != nil && r.online && !busy[r.id] && z.input != "" && !slices.Contains(hidden, z.input) {
			gone = append(gone, id)
		}
	}
	for _, id := range h.memory.Woken {
		if r, z := w.zone(id); z != nil && r.online && !busy[r.id] && z.input != "" && !r.follows(z) {
			own = append(own, id)
		}
	}
	for _, id := range h.memory.Party {
		if r := w.receiver(id); r != nil && r.online && !busy[id] && !r.party {
			over = append(over, id)
		}
	}
	h.mu.Unlock()
	if len(gone)+len(own)+len(over) > 0 {
		h.remember(ctx, func(m *memory) {
			for _, id := range gone {
				delete(m.Earlier, id)
			}
			m.Woken, m.Party = without(m.Woken, own), without(m.Party, over)
		})
	}
}
