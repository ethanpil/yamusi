package house

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ethanpil/yamusi/internal/model"
)

// ResolveAuto answers every question the way that automation needs: it takes the zones it was told to
// use, adds Main where a zone can only follow Main, stops the zones that are in the way, and leaves out
// zones that can't play the source.
const ResolveAuto = "auto"

// choices are the answers to earlier questions. They travel in the option IDs, so the server keeps none of
// them. They name zones, so an answer never covers a zone that wasn't in the question.
type choices struct {
	// add are zones to play in, too, stop are zones to stop, and skip are selected zones to leave out.
	add, stop, skip []string
	auto            bool
	// avoid are zones that can't be added. It isn't an answer, and so not in the ID.
	avoid []string
}

// An ID looks like "add:<zone>,<zone>;stop:<zone>".
const (
	verbAdd  = "add"
	verbStop = "stop"
	verbSkip = "skip"
)

func parseChoices(id string) choices {
	c := choices{auto: id == ResolveAuto}
	for part := range strings.SplitSeq(id, ";") {
		verb, zones, _ := strings.Cut(part, ":")
		if zones == "" {
			continue
		}
		c = c.with(verb, strings.Split(zones, ","))
	}
	return c
}

// Skipped returns the zones that an answer leaves out. Actions that plan nothing here must treat them as not selected.
func Skipped(resolve string) []string { return parseChoices(resolve).skip }

// Answered returns the zones that a request is about with its answer: without those that it leaves out, and with those that it
// adds or stops.
func Answered(zones []string, resolve string) []string {
	c := parseChoices(resolve)
	return union(without(zones, c.skip), c.add, c.stop)
}

// avoiding keeps zones out that can't be added. An answer can be older than do not disturb, or belong to something else.
func (c choices) avoiding(zones []string) choices {
	c.avoid, c.add = zones, without(c.add, zones)
	return c
}

func (c choices) String() string {
	var parts []string
	for _, p := range []struct {
		verb  string
		zones []string
	}{{verbAdd, c.add}, {verbStop, c.stop}, {verbSkip, c.skip}} {
		if len(p.zones) > 0 {
			parts = append(parts, p.verb+":"+strings.Join(p.zones, ","))
		}
	}
	return strings.Join(parts, ";")
}

// with adds an answer. A zone has only one, the latest.
func (c choices) with(verb string, zones []string) choices {
	c.add, c.stop, c.skip = without(c.add, zones), without(c.stop, zones), without(c.skip, zones)
	switch verb {
	case verbAdd:
		c.add = union(c.add, zones)
	case verbStop:
		c.stop = union(c.stop, zones)
	case verbSkip:
		c.skip = union(c.skip, zones)
	}
	return c
}

// maxQuestions ends the search for an answer that works. Each round covers at least one more zone, so it
// is never reached in a home.
const maxQuestions = 100

// planner plans with a set of choices. It returns nil if nothing is left to do.
type planner func(choices) *draft

// settle repeats a plan until it has no problem. It adds Main where zones need it, skips zones that can't play this,
// and has the given verb for other zones that are affected. It returns nil if that leads nowhere: nothing is left to
// play, or a zone that was added can't play it.
func (p planner) settle(c choices, affected string) *draft {
	for range maxQuestions {
		d := p(c)
		switch {
		case d == nil:
			return nil
		case len(d.needMain) > 0:
			c = c.withMains(d)
		case len(d.lost) > 0:
			if !c.auto && overlap(d.lost, c.add) {
				return nil
			}
			c = c.with(verbSkip, d.lost)
		case len(d.behind) > 0:
			if affected == verbAdd && overlap(d.behind, c.avoid) {
				return nil
			}
			c = c.with(affected, d.behind)
		case len(d.affected) > 0:
			if len(without(d.affected, c.add, c.stop)) == 0 {
				return nil
			}
			if affected == verbAdd && overlap(d.affected, c.avoid) {
				return nil
			}
			c = c.with(affected, d.affected)
		default:
			return d
		}
	}
	return nil
}

// unasked plans for music that goes on by itself, when there is nobody to ask. Zones that can't hear it anymore are
// left out. Those that are silent already stay as they are: no input may begin to sound on its own. It returns nil if
// nobody is left, or if other zones would change.
func (p planner) unasked() *draft {
	var c choices
	for range maxQuestions {
		d := p(c)
		if d == nil || len(d.behind)+len(d.affected) > 0 {
			return nil
		}
		var silent, sounding []string
		for _, id := range union(d.needMain, d.lost) {
			if r, z := d.before.zone(id); d.before.sound(r, z) == (source{}) {
				silent = append(silent, id)
			} else {
				sounding = append(sounding, id)
			}
		}
		switch {
		case len(silent) > 0:
			c = c.with(verbSkip, silent)
		case len(sounding) > 0:
			c = c.with(verbStop, sounding)
		case len(d.zones) == 0:
			return nil
		default:
			return d
		}
	}
	return nil
}

// mainsOrZones returns whom an answer to "needs Main" is about: the Mains to add, or the zones to skip.
func mainsOrZones(d *draft, verb string) []string {
	if verb == verbSkip {
		return d.needMain
	}
	var mains []string
	for _, id := range d.needMain {
		r, _ := d.zone(id)
		mains = union(mains, []string{zoneID(r, "main")})
	}
	return mains
}

// withMains adds the Mains that zones need, or leaves the zones out if one of the Mains must not play.
func (c choices) withMains(d *draft) choices {
	if mains := mainsOrZones(d, verbAdd); !overlap(mains, c.avoid) {
		return c.with(verbAdd, mains)
	}
	return c.with(verbSkip, d.needMain)
}

// decide plans, and asks if the plan would do something that nobody agreed to. The draft is nil if no
// zone can play this at all.
func (p planner) decide(c choices, names namer) (*draft, *model.Conflict) {
	if c.auto {
		return p.settle(c, verbStop), nil
	}
	d := p(c)
	if d == nil || !d.any() {
		return d, nil
	}
	conflict := &model.Conflict{}
	// An answer covers only the zones in the question. Another question can follow, but only options that lead
	// somewhere in the end are offered.
	option := func(label, verb string, zones []string) {
		if verb == verbAdd && overlap(zones, c.avoid) {
			return
		}
		answer := c.with(verb, zones)
		later := verb
		if verb == verbSkip {
			later = verbAdd
		}
		if d.leaves {
			later = verbStop // Music that moves can leave them all, but not always take them along.
		}
		if p.settle(answer, later) == nil {
			return
		}
		next := p(answer)
		conflict.Options = append(conflict.Options, model.ConflictOption{
			ID: answer.String(), Label: label, ZoneIDs: union(next.zones, next.released()),
		})
	}
	switch {
	case len(d.needMain) > 0:
		mains := mainsOrZones(d, verbAdd)
		conflict.Kind = model.ConflictNeedsMain
		conflict.Title = "Play in more zones?"
		conflict.Body = names.list(d.needMain) + " can only play this together with " + names.list(mains) + "."
		option("Add "+names.short(mains, "Main"), verbAdd, mains)
		option("Leave out "+names.short(d.needMain, "the zone"), verbSkip, d.needMain)
	case len(d.lost) > 0:
		conflict.Kind = model.ConflictUnreachable
		conflict.Title = "Some zones can't play this"
		conflict.Body = names.list(d.lost) + " can't play this source."
		option("Play in the rest", verbSkip, d.lost)
	case len(d.behind) > 0:
		conflict.Kind = model.ConflictTogether
		conflict.Title = "Stop more zones?"
		conflict.Body = "This also plays in " + names.list(d.behind) + "."
		if len(d.behind) == 1 {
			option("Stop there", verbStop, d.behind)
		} else {
			option("Stop everywhere", verbStop, d.behind)
		}
		if !overlap(d.behind, c.skip) {
			option("Keep playing there", verbAdd, d.behind)
		}
	case d.wakes:
		conflict.Kind = model.ConflictShared
		conflict.Title = "Change more zones?"
		conflict.Body = "This also affects " + names.list(d.affected) + "."
		option("Turn on together", verbAdd, d.affected)
		stop := "Turn off those zones"
		if len(d.affected) == 1 {
			stop = "Turn off that zone"
		}
		option(stop, verbStop, d.affected)
	case len(d.released()) > 0:
		conflict.Kind = model.ConflictFollows
		conflict.Title = "Stop more zones?"
		conflict.Body = names.list(d.affected) + " can't go on playing alone."
		label := "Stop all"
		if len(union(d.stopped, d.affected)) == 2 {
			label = "Stop both"
		}
		option(label, verbStop, d.affected)
	default:
		conflict.Kind = model.ConflictShared
		conflict.Title = "Change more zones?"
		conflict.Body = "This also affects " + names.list(d.affected) + "."
		if !overlap(d.affected, c.skip) {
			option("Play there too", verbAdd, d.affected)
		}
		stop := "Stop those zones"
		if len(d.affected) == 1 {
			stop = "Stop that zone"
		}
		option(stop, verbStop, d.affected)
	}
	return d, conflict
}

// released returns the zones that a release silences. It is empty for plans that play something.
func (d *draft) released() []string {
	if d.lead != "" {
		return nil
	}
	return d.stopped
}

// maxLabelName is how long a name in a button may be.
const maxLabelName = 14

// namer writes zones for people.
type namer struct{ world *world }

// name returns the zone's name for a sentence, with the receiver's if another zone has the same one.
func (n namer) name(id string) string {
	r, z := n.world.zone(id)
	if z == nil {
		return id
	}
	same := n.world.zoneIDs(func(_ *receiver, other *zone) bool { return strings.EqualFold(other.name, z.name) })
	if len(same) > 1 {
		return model.Isolated(z.name) + " (" + model.Isolated(r.name) + ")"
	}
	return model.Isolated(z.name)
}

func (n namer) list(ids []string) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = n.name(id)
	}
	switch {
	case len(names) == 0:
		return ""
	case len(names) == 1:
		return names[0]
	case len(names) <= 3:
		last := len(names) - 1
		return strings.Join(names[:last], ", ") + " and " + names[last]
	default:
		return strings.Join(names[:2], ", ") + ", and " + strconv.Itoa(len(names)-2) + " more"
	}
}

// short returns a name that fits in a button, or else a general word.
func (n namer) short(ids []string, otherwise string) string {
	if len(ids) == 1 {
		if _, z := n.world.zone(ids[0]); z != nil && utf8.RuneCountInString(z.name) <= maxLabelName {
			return model.Isolated(z.name)
		}
	}
	if len(ids) > 1 {
		return strconv.Itoa(len(ids)) + " zones"
	}
	return otherwise
}
