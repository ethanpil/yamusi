package house

import (
	"cmp"
	"maps"
	"slices"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// This file decides how zones get to hear something. It only thinks: it takes a world, tries the
// possible ways on copies of it, and returns the steps of the best one. The rule that zones that
// weren't selected never change is enforced here, by comparing what every zone hears before and
// after. See conflict.go for the questions that follow from it.

// connectTask is to play one source in the selected zones.
type connectTask struct {
	zones []string
	// off are zones to turn off. An answer can also want them in.
	off   []string
	input string
	// receiver limits whose input it is. Empty means any.
	receiver string
	// keep is the receiver whose network player already plays it for some of the zones. Empty means
	// that something new starts.
	keep string
	// leaves lets the music of keep leave all other zones. from are those that people selected. ours says that it was
	// yamusi's when this began.
	leaves bool
	from   []string
	ours   bool
	// fresh is true if the input is about to play something else, which zones that hear it already would notice.
	fresh bool
	// plain are receivers that weren't in party mode before yamusi turned it on for a moment. It ends if the zones can do
	// without it. Otherwise, they would follow Main from now on.
	plain []string
}

// releaseTask is to silence zones.
type releaseTask struct {
	zones []string
	// off also turns them off.
	off bool
	// hush are those of the zones that go back to the silence that they were in. They stay on, but their own inputs must not
	// begin to sound, so those that can't be silent otherwise are turned off. party are receivers whose party mode belongs
	// to how things were, so it doesn't end.
	hush, party []string
}

// plan is what to do and what comes of it.
type plan struct {
	steps []step
	// target is what the selected zones will hear. lead is the zone that plays it.
	target source
	lead   string
	// zones are the selected zones that will hear it, and stopped the ones that people agreed to stop.
	zones, stopped []string
	// restart is true when the music has to be started, because it is new or was interrupted.
	restart bool
	moves   []move
	// wakes is true for a plan that only turns zones on.
	wakes bool
	// leaves is that of the connectTask.
	leaves bool
	// carries is true if some steps are only there so that other zones go on.
	carries bool
	// kept is the receiver that played the target's music before.
	kept string
	// ended are the sources that nobody hears anymore.
	ended []source
	// hush and party are those of the releaseTask.
	hush, party []string
}

// move is music of yamusi that goes on from another receiver.
type move struct {
	from, to source
	lead     string
	zones    []string
	// again is true once rescue made another plan with the same leader.
	again bool
}

// trouble is why a plan can't be carried out without asking.
type trouble struct {
	// needMain are selected zones that hear this only together with Main, which isn't selected.
	needMain []string
	// lost are selected zones that can't hear it at all.
	lost []string
	// affected are the zones that nobody selected but that would change.
	affected []string
	// behind are the zones that nobody selected, and that hear the music that is about to leave them.
	behind []string
}

func (t trouble) any() bool { return len(t.needMain)+len(t.lost)+len(t.behind)+len(t.affected) > 0 }

// draft is a plan in progress. Its world is what the steps so far lead to.
type draft struct {
	*world
	before *world
	plan
	trouble
}

func newDraft(w *world) *draft { return &draft{world: w.clone(), before: w} }

func (d *draft) fork() *draft {
	c := *d
	c.world = d.clone()
	c.steps = slices.Clone(d.steps)
	c.moves = slices.Clone(d.moves)
	c.ended = slices.Clone(d.ended)
	return &c
}

func (d *draft) do(s step) {
	d.steps = append(d.steps, s)
	d.apply(s)
}

// planConnect finds the best way to carry out a task, without the zones that c skips. It returns nil if
// no zone can play it.
func planConnect(w *world, task connectTask, c choices) *draft {
	zones := without(union(task.zones, c.add), c.skip, c.stop)
	if task.keep != "" && !task.ours && !(w.owned[task.keep] && task.input == yxc.InputServer) {
		// Only yamusi's own music can go on from another receiver.
		task.receiver = task.keep
	}
	task.off = without(task.off, c.add)
	zones = without(zones, task.off)
	stop := union(c.stop, task.off)
	var behind []string
	if task.leaves {
		// Zones that don't hear it anymore are left alone.
		hear := without(w.listeners(source{task.keep, task.input}), zones, task.off)
		behind = without(hear, without(task.from, c.skip), c.stop)
		task.from = without(hear, behind)
		stop = without(stop, task.from)
	}
	var best *draft
	for _, lead := range candidates(w, zones, task.input, task.receiver) {
		d := connectFrom(w, task, zones, stop, lead)
		d.behind, d.leaves = behind, task.leaves
		d.affected = without(d.affected, behind)
		if best == nil || better(d, best, task) {
			best = d
		}
	}
	if best == nil {
		if best = onlyFollowers(w, zones, task); best != nil {
			best.leaves = task.leaves
		}
	}
	return best
}

// onlyFollowers returns a draft without steps if zones could play an input together with Main, or else nil.
func onlyFollowers(w *world, zones []string, task connectTask) *draft {
	d := newDraft(w)
	for _, r := range d.receivers {
		if !r.online || (task.receiver != "" && r.id != task.receiver) || (task.input == yxc.InputServer && !r.playable) {
			continue
		}
		for _, key := range r.ways(zones, task.input).needMain {
			d.needMain = append(d.needMain, zoneID(r, key))
		}
	}
	if len(d.needMain) == 0 {
		return nil
	}
	return d
}

// candidates lists the zones that can play an input themselves. One per receiver and way of leading is
// enough, but there are so few that all are tried.
func candidates(w *world, zones []string, input, receiverID string) []string {
	return slices.DeleteFunc(slices.Clone(zones), func(id string) bool {
		r, z := w.zone(id)
		return r == nil || !r.online || !slices.Contains(r.ways(zones, input).own, z.key) ||
			(receiverID != "" && r.id != receiverID) || (input == yxc.InputServer && !r.playable)
	})
}

// connectFrom plans with one zone as the leader. stop are all zones that fall silent, those to turn off included.
func connectFrom(w *world, task connectTask, zones, stop []string, lead string) *draft {
	d := newDraft(w)
	r, _ := w.zone(lead)
	used := map[string]bool{}
	for _, id := range zones {
		if owner, _ := w.zone(id); owner != nil && (owner != r || r.isNetwork(task.input)) {
			used[owner.id] = true
		}
	}
	for _, id := range task.plain {
		d.endStrayParty(d.receiver(id), zones, task.input, r.id)
	}
	d.continueOthers(union(zones, stop, task.from), used, source{task.keep, task.input})
	if len(task.off) > 0 {
		d.silence(task.off, task.off, used)
	}
	d.silence(stop, nil, used)
	reached := d.route(zones, task.input, lead, task.keep != r.id)
	d.endOurParty(r.id, nil)

	d.target, d.lead, d.zones, d.stopped = source{r.id, task.input}, lead, reached, union(stop, task.from)
	if task.leaves {
		d.carries = true // Halfway, the music can be nowhere.
		d.leave(task.from)
	}
	if task.input == yxc.InputServer { // Otherwise, yamusi's music can go on there in another zone.
		d.kept = task.keep
	}
	d.restart = task.keep != r.id || d.receiver(r.id).cut
	// Party mode wakes zones, also those that were to be stopped.
	d.turnOff(slices.DeleteFunc(slices.Clone(stop), func(id string) bool {
		owner, z := d.zone(id)
		return owner == nil || d.source(owner, z) != d.target && !slices.Contains(task.off, id)
	}))
	d.noteEnded(task.keep)
	d.affected = d.changes(union(zones, d.stopped), func(s source) source {
		switch {
		case s == d.target && task.fresh:
			return source{r.id, "new"}
		case s != d.target || !r.isNetwork(task.input):
			return s
		case task.keep != "":
			return source{task.keep, task.input}
		case task.input == yxc.InputServer:
			return source{r.id, "new"}
		default:
			return s
		}
	})
	return d
}

// leave silences the zones that music moves away from, as the last thing: until then, it goes on there.
func (d *draft) leave(zones []string) {
	first := len(d.steps)
	d.silence(zones, nil, nil)
	d.turnOff(slices.DeleteFunc(slices.Clone(zones), func(id string) bool {
		r, z := d.zone(id)
		return d.source(r, z) != d.target
	}))
	for _, id := range zones {
		r, _ := d.zone(id)
		d.endOurParty(r.id, zones)
	}
	for i := range d.steps[first:] {
		d.steps[first+i].last = true
	}
}

// better compares two ways to do the same: first by what people hear, then by how little changes, and
// then as the design says: prefer who already leads, and who has the most selected zones.
func better(a, b *draft, task connectTask) bool {
	flag := func(yes bool) int {
		if yes {
			return 1
		}
		return 0
	}
	leads := func(d *draft) int {
		return flag(d.before.receiver(d.target.receiver).link.role == yxc.RoleServer)
	}
	return cmp.Or(
		cmp.Compare(len(b.lost), len(a.lost)),
		cmp.Compare(len(b.needMain), len(a.needMain)),
		cmp.Compare(flag(task.keep != "" && !a.restart), flag(task.keep != "" && !b.restart)),
		cmp.Compare(len(b.affected), len(a.affected)),
		cmp.Compare(leads(a), leads(b)),
		cmp.Compare(a.near(), b.near()),
		cmp.Compare(len(b.steps), len(a.steps)),
	) > 0
}

// near counts the selected zones on the leading receiver.
func (d *draft) near() int {
	n := 0
	for _, id := range d.zones {
		if r, _ := d.zone(id); r.id == d.target.receiver {
			n++
		}
	}
	return n
}

// changes lists the zones outside of expected that hear something else than before, or were turned on or
// off. as translates what they hear now, for music that is new or came from elsewhere.
func (d *draft) changes(expected []string, as func(source) source) []string {
	before, after := d.before.withBusy(), d.withBusy()
	return before.zoneIDs(func(r *receiver, z *zone) bool {
		if !r.online || slices.Contains(expected, z.id) || slices.Contains(before.chosen, z.id) && !d.receiver(r.id).online {
			return false
		}
		now, zoneNow := after.zone(z.id)
		if z.on != zoneNow.on {
			return true
		}
		if z.on && before.finished(before.source(r, z)) {
			return false
		}
		heard := before.sound(r, z)
		hears := after.source(now, zoneNow)
		if hears != d.target {
			// What plays in the target now is new, so that it was silent before doesn't matter.
			hears = after.sound(now, zoneNow)
		}
		for _, m := range d.moves {
			if hears == m.to {
				return m.from != heard
			}
		}
		return as(hears) != heard
	})
}

// way is how a zone gets to hear what its receiver plays.
type way int

const (
	wayNone way = iota
	wayOwn
	// waySync and wayParty need Main to play it.
	waySync
	wayParty
	// wayNeedsMain means that one of those two would work with Main.
	wayNeedsMain
)

func (r *receiver) way(z *zone, input string, withMain bool) way {
	main := r.zone(yxc.ZoneMain)
	viaMain := z.key != yxc.ZoneMain && main != nil && main.features.HasInput(input)
	switch {
	case viaMain && withMain && r.party && z.canParty(input):
		return wayParty
	case z.features.HasInput(input):
		return wayOwn
	case !viaMain:
		return wayNone
	case z.features.HasInput(yxc.InputMainSync):
		if withMain {
			return waySync
		}
		return wayNeedsMain
	case r.features.HasFunc(yxc.FuncPartyMode) && z.canParty(input):
		if withMain {
			return wayParty
		}
		return wayNeedsMain
	default:
		return wayNone
	}
}

// ways sorts the selected zones of one receiver.
type ways struct {
	own, sync, party, needMain, lost []string // Zone keys.
}

func (r *receiver) ways(zones []string, input string) ways {
	withMain := slices.Contains(zones, zoneID(r, yxc.ZoneMain))
	var w ways
	for i := range r.zones {
		z := &r.zones[i]
		if !slices.Contains(zones, z.id) {
			continue
		}
		list := map[way]*[]string{
			wayOwn: &w.own, waySync: &w.sync, wayParty: &w.party, wayNeedsMain: &w.needMain, wayNone: &w.lost,
		}[r.way(z, input, withMain)]
		*list = append(*list, z.key)
	}
	return w
}

func (w ways) reached() []string { return slices.Concat(w.own, w.sync, w.party) }

// route adds the steps that let zones hear an input of the leading zone. It returns the zones that will. fresh is true
// if the leader's network player is about to play something else.
func (d *draft) route(zones []string, input, lead string, fresh bool) (reached []string) {
	r, z := d.zone(lead)
	leadKey := z.key
	note := func(r *receiver, w ways) {
		for _, key := range w.reached() {
			reached = append(reached, zoneID(r, key))
		}
	}
	var clients []*receiver
	byClient := map[string]ways{}
	for _, c := range d.receivers {
		if c == r || !slices.ContainsFunc(c.zones, func(z zone) bool { return slices.Contains(zones, z.id) }) {
			continue
		}
		w := c.ways(zones, yxc.InputMCLink)
		if len(clients) >= r.features.Distribution.MaxClients() || !canLink(r, leadKey, input, c) {
			w = ways{lost: slices.Concat(w.reached(), w.needMain, w.lost)}
		}
		for _, key := range w.needMain {
			d.needMain = append(d.needMain, zoneID(c, key))
		}
		for _, key := range w.lost {
			d.lost = append(d.lost, zoneID(c, key))
		}
		if len(w.own) > 0 {
			clients = append(clients, c)
			byClient[c.id] = w
			note(c, w)
		}
	}
	own := r.ways(zones, input)
	note(r, own)
	for _, key := range own.needMain {
		d.needMain = append(d.needMain, zoneID(r, key))
	}
	for _, key := range own.lost {
		d.lost = append(d.lost, zoneID(r, key))
	}

	if len(clients) > 0 || !d.linkedForOthers(r, zones, input) {
		d.freeForGroup(r, leadKey, clients)
	}
	d.wake(r, own)
	d.tune(r, own, input)
	for _, c := range clients {
		w := byClient[c.id]
		d.wake(c, w)
		d.endPartyFor(c, w)
	}
	if joins := d.joins(r, clients, byClient); len(joins) > 0 {
		if fresh && input == yxc.InputServer && r.player == input && !r.quiet {
			d.do(step{kind: stepStop, receiver: r.id}) // Or the others would hear the old music first.
		}
		d.do(step{kind: stepLink, receiver: r.id, zones: []string{leadKey}, joins: joins})
	}
	for _, c := range clients {
		d.tune(c, byClient[c.id], yxc.InputMCLink)
	}
	slices.Sort(reached)
	return reached
}

func canLink(leader *receiver, zoneKey, input string, client *receiver) bool {
	return client.online && client.ip != "" && client.ip != leader.ip && leader.linkable(input) &&
		leader.features.Distribution.CanServe(zoneKey) &&
		leader.features.Distribution.CanLead(&client.features.Distribution)
}

// linkedForOthers reports whether a receiver leads or follows a group with a zone that isn't selected and goes on with
// what it plays while the selected ones hear an input. That group is in nobody's way.
func (d *draft) linkedForOthers(r *receiver, zones []string, input string) bool {
	if r.link.role == yxc.RoleClient {
		return !r.isNetwork(input) && slices.ContainsFunc(r.zones, func(z zone) bool {
			return z.input == yxc.InputMCLink && !r.inParty(&z) && !slices.Contains(zones, z.id) && d.sound(r, &z) != (source{})
		})
	}
	if r.link.role != yxc.RoleServer {
		return false
	}
	z := r.zone(r.link.zone)
	if z == nil || slices.Contains(zones, z.id) || r.follows(z) {
		return false
	}
	return d.sound(r, z) != (source{}) && !(r.isNetwork(z.input) && r.isNetwork(input))
}

// freeForGroup ends the links that stand in the way. The group that r leads is kept if it sends the right
// zone, but only for the given clients.
func (d *draft) freeForGroup(r *receiver, zoneKey string, clients []*receiver) {
	switch {
	case r.link.role == yxc.RoleClient:
		d.leaveGroup(r)
	case r.link.role == yxc.RoleServer && (len(clients) == 0 || r.link.zone != zoneKey):
		d.keepClients(r, nil)
	case r.link.role == yxc.RoleServer:
		d.keepClients(r, clients)
	}
	for _, c := range clients {
		switch leader, _ := d.leader(c); {
		case c.link.role == yxc.RoleServer:
			d.keepClients(c, nil)
		case c.link.role == yxc.RoleClient && leader != r:
			d.leaveGroup(c)
		}
	}
}

// keepClients removes all other clients of a leader. The group ends if none is left.
func (d *draft) keepClients(leader *receiver, clients []*receiver) {
	s := step{kind: stepUnlink, receiver: leader.id}
	stay := 0
	for _, ip := range leader.link.clients {
		switch c := d.at(ip); {
		case c == nil:
			s.strangers = append(s.strangers, ip)
		case slices.Contains(clients, c):
			stay++
		default:
			s.leaves = append(s.leaves, c.id)
		}
	}
	s.end = stay == 0
	if s.end || len(s.leaves)+len(s.strangers) > 0 {
		d.do(s)
	}
}

// leaveGroup takes one client out of its group.
func (d *draft) leaveGroup(client *receiver) {
	leader, _ := d.leader(client)
	if leader == nil {
		d.do(step{kind: stepUnlink, leaves: []string{client.id}})
		return
	}
	var stay []*receiver
	for _, ip := range leader.link.clients {
		if c := d.at(ip); c != nil && c != client {
			stay = append(stay, c)
		}
	}
	d.keepClients(leader, stay)
}

// wake turns on the zones that are off. Receivers take no input in standby.
func (d *draft) wake(r *receiver, w ways) {
	var asleep []string
	for _, key := range w.reached() {
		if !r.zone(key).on {
			asleep = append(asleep, key)
		}
	}
	if len(asleep) > 0 {
		d.do(step{kind: stepPower, receiver: r.id, zones: asleep, on: true})
	}
}

// endPartyFor turns party mode off if it keeps a zone from having its own input.
func (d *draft) endPartyFor(r *receiver, w ways) {
	if !slices.ContainsFunc(w.own, func(key string) bool { return r.inParty(r.zone(key)) }) {
		return
	}
	for i := range r.zones {
		r.zones[i].guessed = r.inParty(&r.zones[i])
	}
	d.do(step{kind: stepParty, receiver: r.id, on: false})
	// That can turn the zones off.
	d.wake(r, w)
}

// endStrayParty ends the party mode that yamusi started if all zones that follow are about to hear an input that they have
// themselves. leader is the ID of the receiver that plays it.
func (d *draft) endStrayParty(r *receiver, zones []string, input, leader string) {
	if r == nil || !r.party || !r.partyIsOurs {
		return
	}
	if r.id != leader {
		input = yxc.InputMCLink
	}
	var followers []string
	for i := range r.zones {
		if z := &r.zones[i]; z.on && r.inParty(z) {
			if !slices.Contains(zones, z.id) || !z.features.HasInput(input) {
				return
			}
			followers = append(followers, z.key)
		}
	}
	d.endPartyFor(r, ways{own: followers})
}

// tune gives the zones of one receiver their inputs.
func (d *draft) tune(r *receiver, w ways, input string) {
	d.endPartyFor(r, w)
	for _, key := range w.own {
		if z := r.zone(key); z.input != input || z.guessed {
			z.guessed = false
			d.do(step{kind: stepInput, receiver: r.id, zones: []string{key}, input: input})
		}
	}
	for _, key := range w.sync {
		if z := r.zone(key); z.input != yxc.InputMainSync || z.guessed {
			z.guessed = false
			d.do(step{kind: stepInput, receiver: r.id, zones: []string{key}, input: yxc.InputMainSync})
		}
	}
	if len(w.party) > 0 && !r.party {
		d.do(step{kind: stepParty, receiver: r.id, on: true})
	}
}

// joins lists the clients that aren't in the group yet.
func (d *draft) joins(r *receiver, clients []*receiver, byClient map[string]ways) []join {
	var list []join
	for _, c := range clients {
		if leader, _ := d.leader(c); leader != r {
			w := byClient[c.id]
			list = append(list, join{receiver: c.id, zones: w.own, followers: slices.Concat(w.sync, w.party)})
		}
	}
	return list
}

// continueOthers looks after the zones that hear the same as the leaving ones, or whose music comes from a
// network player that is about to be used for something else. It rebuilds what they hear without the leaving
// zones. Music of yamusi may go on from another receiver. If there is no way, it changes nothing, and the
// zones show up as affected. keep is left alone.
func (d *draft) continueOthers(leaving []string, used map[string]bool, keep source) {
	for _, s := range d.before.sources() {
		if s == keep || d.before.finished(s) {
			continue
		}
		playing := d.before.listeners(s)
		network := d.before.receiver(s.receiver).isNetwork(s.input)
		concerned := network && used[s.receiver]
		var rest []string
		for _, id := range playing {
			r, _ := d.before.zone(id)
			taken := used[r.id] && (network || r.id != s.receiver)
			concerned = concerned || taken || slices.Contains(leaving, id)
			if !taken && !slices.Contains(leaving, id) {
				rest = append(rest, id)
			}
		}
		if !concerned || len(rest) == 0 {
			continue
		}
		movable := s.input == yxc.InputServer && d.owned[s.receiver]
		if next := d.carryOn(s, rest, used, movable); next != nil {
			next.carries = d.carries || len(next.steps) > len(d.steps)
			*d = *next
		}
	}
}

func (d *draft) carryOn(s source, zones []string, used map[string]bool, movable bool) *draft {
	var best *draft
	var bestRank int
	for _, lead := range candidates(d.world, zones, s.input, "") {
		r, _ := d.zone(lead)
		if r.id != s.receiver && !movable || used[r.id] && r.isNetwork(s.input) {
			continue
		}
		next := d.fork()
		next.needMain, next.lost = nil, nil
		reached := next.route(zones, s.input, lead, r.id != s.receiver)
		restart := r.id != s.receiver || next.receiver(r.id).cut && r.isNetwork(s.input)
		if len(next.needMain)+len(next.lost) > 0 || restart && !movable {
			continue
		}
		rank := len(next.steps)
		if restart {
			rank += 1000
		}
		if best != nil && rank >= bestRank {
			continue
		}
		to := source{r.id, s.input}
		if restart {
			next.moves = append(next.moves, move{from: s, to: to, lead: lead, zones: reached})
			next.own(s.receiver, false)
			next.own(r.id, true)
		}
		best, bestRank = next, rank
	}
	return best
}

// sources lists everything that is heard, in a fixed order.
func (w *world) sources() []source {
	var all []source
	for _, r := range w.receivers {
		for i := range r.zones {
			if s := w.sound(r, &r.zones[i]); s != (source{}) && !slices.Contains(all, s) {
				all = append(all, s)
			}
		}
	}
	return all
}

// silence ends what the zones hear, with as little else as possible: music that nobody else hears stops,
// linked receivers leave and get their earlier inputs back, or go back to standby if yamusi woke them for this, and
// whatever still makes a sound is turned off, like the zones in off.
// Zones on used receivers can only be turned off.
func (d *draft) silence(zones, off []string, used map[string]bool) {
	heard := map[string]source{}
	for _, id := range zones {
		if r, z := d.before.zone(id); r != nil && r.online && z.on {
			heard[id] = d.before.sound(r, z)
		}
	}
	d.stopMusic(zones, used)
	for _, r := range d.receivers {
		if r.online && !used[r.id] {
			d.goHome(r, zones, off)
		}
	}
	d.turnOff(slices.DeleteFunc(slices.Clone(zones), func(id string) bool {
		was, wasOn := heard[id]
		if !wasOn {
			return true
		}
		r, z := d.zone(id)
		return !slices.Contains(off, id) && (was == source{} || d.source(r, z) != was || d.silent(was)) && !used[r.id]
	}))
	for id := range heard {
		if r, _ := d.zone(id); !used[r.id] {
			d.endOurParty(r.id, zones)
		}
	}
}

// stopMusic stops the network players that only the given zones hear.
func (d *draft) stopMusic(zones []string, used map[string]bool) {
	for _, s := range d.before.sources() {
		r := d.receiver(s.receiver)
		if used[r.id] || !r.isNetwork(s.input) || !overlap(d.before.listeners(s), zones) {
			continue
		}
		if len(without(d.listeners(s), zones)) > 0 && !d.before.finished(s) {
			continue
		}
		if !r.quiet && r.player == s.input {
			d.do(step{kind: stepStop, receiver: r.id})
		}
		// It isn't yamusi's music anymore, so it counts as silent.
		d.own(s.receiver, false)
	}
}

// own notes whether a receiver plays yamusi's music.
func (d *draft) own(receiverID string, yes bool) {
	d.owned = maps.Clone(d.owned)
	if d.owned == nil {
		d.owned = map[string]bool{}
	}
	d.owned[receiverID] = yes
}

// noteEnded lists the music that nobody hears anymore. keep names music that goes on, wherever it plays.
func (d *draft) noteEnded(keep string) {
	for _, s := range d.before.sources() {
		moved := slices.ContainsFunc(d.moves, func(m move) bool { return m.from == s })
		if !d.before.receiver(s.receiver).isNetwork(s.input) || moved ||
			s == d.target && !(d.restart && s.input == yxc.InputServer) || keep != "" && s == (source{keep, d.target.input}) {
			continue
		}
		if s == d.target || len(d.listeners(s)) == 0 {
			d.ended = append(d.ended, s)
		}
	}
}

// goHome gives leaving zones their own inputs back, and takes a receiver out of its group if nobody else needs
// that. Those in off are about to be turned off anyway.
func (d *draft) goHome(r *receiver, leaving, off []string) {
	send := func(z *zone) {
		switch home := z.home(); {
		case !z.on || home == "":
			// Zones that are off keep mc_link. They can't change, and are silent when they wake.
		case !slices.Contains(off, z.id) && (z.woken && home != yxc.InputServer || d.mustHush(r, z, home)):
			d.turnOff([]string{z.id}) // It was off or silent before the music, and its input could make a sound.
		default:
			d.do(step{kind: stepInput, receiver: r.id, zones: []string{z.key}, input: home, quiet: true})
		}
	}
	for i := range r.zones {
		z := &r.zones[i]
		if z.input == yxc.InputMainSync && z.earlier != "" && !r.inParty(z) && slices.Contains(leaving, z.id) {
			send(z)
		}
	}
	var linked []string
	for i := range r.zones {
		z := &r.zones[i]
		if r.inParty(z) || z.input != yxc.InputMCLink {
			continue
		}
		if !slices.Contains(leaving, z.id) {
			return
		}
		linked = append(linked, z.key)
	}
	if r.link.role == yxc.RoleServer && !d.hasListeners(r, leaving) {
		if zone := r.zone(r.link.zone); zone != nil && slices.Contains(leaving, zone.id) {
			d.keepClients(r, nil)
		}
	}
	if len(linked) == 0 {
		return
	}
	if r.link.role == yxc.RoleClient {
		d.leaveGroup(r)
	}
	for _, key := range linked {
		if z := r.zone(key); z.input == yxc.InputMCLink {
			send(z)
		}
	}
}

// hasListeners reports whether a zone outside of leaving hears what a leader sends.
func (d *draft) hasListeners(leader *receiver, leaving []string) bool {
	s := d.sound(leader, leader.zone(leader.link.zone))
	return s != (source{}) && len(without(d.listeners(s), leaving)) > 0
}

// home returns the input to go back to after a link. Without a better one it is silence.
func (z *zone) home() string {
	if z.earlier != "" && z.earlier != yxc.InputMCLink && z.earlier != yxc.InputMainSync && z.features.HasInput(z.earlier) {
		return z.earlier
	}
	if z.features.HasInput(yxc.InputServer) {
		return yxc.InputServer
	}
	return ""
}

func (d *draft) turnOff(zones []string) {
	for _, r := range d.receivers {
		var keys []string
		for i := range r.zones {
			if z := &r.zones[i]; z.on && slices.Contains(zones, z.id) {
				keys = append(keys, z.key)
			}
		}
		if len(keys) > 0 {
			d.do(step{kind: stepPower, receiver: r.id, zones: keys, on: false})
		}
	}
}

// mustHush reports whether a zone goes back to silence, but would hear its own input.
func (d *draft) mustHush(r *receiver, z *zone, input string) bool {
	return slices.Contains(d.hush, z.id) && !r.isNetwork(input)
}

// endOurParty ends the party mode that yamusi started once at most the leaving zones follow, in silence.
// They stay on, except for zones that yamusi woke or that go back to silence, because their own inputs could make a sound.
func (d *draft) endOurParty(receiverID string, leaving []string) {
	r := d.receiver(receiverID)
	if !r.party || !r.partyIsOurs || slices.Contains(d.party, r.id) {
		return
	}
	var followers, noisy []string
	for i := range r.zones {
		if z := &r.zones[i]; z.on && r.inParty(z) {
			if d.sound(r, z) != (source{}) || !slices.Contains(leaving, z.id) {
				return
			}
			if z.woken && z.input != yxc.InputServer || d.mustHush(r, z, z.input) {
				noisy = append(noisy, z.id)
				continue
			}
			followers = append(followers, z.key)
		}
	}
	d.turnOff(noisy)
	d.do(step{kind: stepParty, receiver: r.id, on: false})
	if len(followers) > 0 {
		d.do(step{kind: stepPower, receiver: r.id, zones: followers, on: true})
	}
}

// planRelease silences zones and lets the others go on.
func planRelease(w *world, task releaseTask, c choices) *draft {
	d := newDraft(w)
	d.hush, d.party = task.hush, task.party
	leaving := without(union(task.zones, c.stop, c.add), c.skip)
	leaving = slices.DeleteFunc(leaving, func(id string) bool {
		r, _ := w.zone(id)
		return r == nil || !r.online
	})
	d.continueOthers(leaving, nil, source{})
	d.needMain, d.lost = nil, nil
	var off []string
	if task.off {
		off = without(leaving, task.hush)
	}
	d.silence(leaving, off, nil)
	d.turnOff(d.zoneIDs(func(r *receiver, z *zone) bool { return slices.Contains(task.hush, z.id) && d.sound(r, z) != source{} }))
	d.stopped = leaving
	d.noteEnded("")
	d.affected = d.changes(union(leaving, c.stop), func(s source) source { return s })
	return d
}

// planPartyBack turns party mode on again after something ended it. Nobody may notice more of that than that the followers,
// which were on before, are on again. Otherwise, all that would change count as affected.
func planPartyBack(w *world, receiverID string, followers []string, ours bool) *draft {
	d := newDraft(w)
	d.wakes = true
	r := d.receiver(receiverID)
	main := r.zone(yxc.ZoneMain)
	if r.party {
		return d
	}
	if !main.on { // Receivers refuse party mode then.
		d.affected = []string{main.id}
		return d
	}
	d.do(step{kind: stepParty, receiver: r.id, on: true, theirs: !ours})
	d.stopped = followers
	d.affected = w.zoneIDs(func(before *receiver, z *zone) bool {
		now, zoneNow := d.zone(z.id)
		wakes := !z.on && zoneNow.on && slices.Contains(followers, z.id)
		return z.on != zoneNow.on && !wakes || w.sound(before, z) != d.sound(now, zoneNow)
	})
	return d
}

// planPowerOn turns zones on. Zones that follow them, such as in party mode, can begin to sound then.
func planPowerOn(w *world, zones []string, c choices) *draft {
	d := newDraft(w)
	d.wakes = true
	d.turnOff(c.stop)
	d.stopped = without(union(zones, c.add), c.skip, c.stop)
	for _, r := range d.receivers {
		if r.online {
			d.wake(r, ways{own: r.keys(d.stopped)})
		}
	}
	d.affected = d.changes(union(d.stopped, c.stop), func(s source) source { return s })
	return d
}

func union(lists ...[]string) []string {
	var all []string
	for _, list := range lists {
		for _, id := range list {
			if !slices.Contains(all, id) {
				all = append(all, id)
			}
		}
	}
	return all
}

func without(list []string, removed ...[]string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(id string) bool {
		return slices.ContainsFunc(removed, func(r []string) bool { return slices.Contains(r, id) })
	})
}

func overlap(a, b []string) bool {
	return slices.ContainsFunc(a, func(id string) bool { return slices.Contains(b, id) })
}
