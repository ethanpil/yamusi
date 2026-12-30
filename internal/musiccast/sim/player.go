package sim

import (
	"context"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

type playStatus int

const (
	stopped playStatus = iota
	// loading lasts until the first sound of pushed music.
	loading
	playing
	paused
)

// unknownPlayTime is what play_time holds without a position.
const unknownPlayTime = -60000

// Bits of an attribute that only this package needs by name.
const (
	radioAttributes  = yxc.CanPlay | yxc.CanStop | yxc.CanLink
	trackAttributes  = radioAttributes | yxc.CanPause | yxc.CanPrevious | yxc.CanNext | yxc.CanRepeat | yxc.CanShuffle
	pushedAttributes = radioAttributes | yxc.CanPause | yxc.IsPushed
)

// item is something that the network player plays: media that a controller pushed, or a made-up
// station or track of a built-in source, which makes no network requests.
type item struct {
	input  string
	pushed bool
	// uri and meta are what a controller sent.
	uri, meta string

	title, artist, album, art string
	// duration is 0 for stations and when it is unknown.
	duration time.Duration
	// size is the length of the file in bytes, or 0 when it is unknown.
	size   int64
	format mediaFormat
	// ranges is true when the server lets the receiver start in the middle.
	ranges bool
}

func (it *item) label() string {
	if it.pushed {
		return it.uri
	}
	return it.title
}

func (it *item) attributes() int {
	switch {
	case it.pushed:
		return pushedAttributes
	case it.duration == 0:
		return radioAttributes
	default:
		return trackAttributes
	}
}

// program is what a built-in source plays: a station, or tracks in a row.
type program struct {
	items []item
	index int
}

// player is the network and USB player that all zones share.
type player struct {
	input  string
	item   *item
	status playStatus
	// base is the position when the clock was last started, at since.
	base  time.Duration
	since time.Time
	end   alarm
	// drained is true when all data of an item of unknown length has been read.
	drained bool
	// run changes whenever something starts or stops. A download of an earlier run is ignored.
	run     uint
	cancel  context.CancelFunc
	program *program
	// last holds what built-in sources go on with when they are selected again.
	last            map[string]*program
	repeat, shuffle string
	artID           int
}

func newPlayer() player {
	return player{
		input: yxc.InputServer, last: map[string]*program{}, repeat: "off", shuffle: "off",
		cancel: func() {},
	}
}

// position returns how far the item has played.
func (r *Receiver) position() time.Duration {
	p := &r.player
	position := p.base
	if p.status == playing {
		position += time.Duration(float64(time.Since(p.since)) * r.options.Speed)
	}
	if p.item != nil && p.item.duration > 0 {
		position = min(position, p.item.duration)
	}
	return position
}

func (r *Receiver) playInfoChanged() {
	r.changed("netusb", "play_info_updated", true)
	for _, client := range r.linkedClients() {
		client.changed("netusb", "play_info_updated", true)
	}
}

// playProgram plays something of a built-in source.
func (r *Receiver) playProgram(p *program) {
	it := p.items[p.index]
	r.player.program = p
	r.player.last[it.input] = p
	r.stored.remember(&it)
	r.changed("netusb", "recent_info_updated", true)
	r.start(&it, 0)
	r.startClock()
}

// start makes an item the current one. Pushed media begins to load. Others wait for startClock.
func (r *Receiver) start(it *item, at time.Duration) {
	r.endRun()
	p := &r.player
	if p.item != it {
		p.artID = (p.artID + 1) % 10_000
	}
	p.item, p.status, p.base, p.drained = it, loading, at, false
	if it.pushed {
		r.fetch(it, at)
	}
	r.playInfoChanged()
}

func (r *Receiver) endRun() {
	r.player.run++
	r.player.end.stop()
	r.player.cancel()
	r.player.cancel = func() {}
}

// startClock begins or continues to play the current item.
func (r *Receiver) startClock() {
	p := &r.player
	p.status, p.since = playing, time.Now()
	if p.item.duration > 0 {
		p.end.start(r, r.real(p.item.duration-p.base), r.finish)
	}
	r.playInfoChanged()
	r.finishDrained()
}

// finishDrained ends an item of unknown length where its data ends, but not while it is paused.
func (r *Receiver) finishDrained() {
	if r.player.drained && r.player.status == playing {
		r.finish()
	}
}

func (r *Receiver) pausePlayer() {
	r.player.base = r.position()
	r.player.status = paused
	r.player.end.stop()
	r.playInfoChanged()
}

// stopPlayer ends playback. The item stays, and so does its text in getPlayInfo.
func (r *Receiver) stopPlayer() {
	if r.player.status == stopped {
		return
	}
	r.endRun()
	r.player.status, r.player.base = stopped, 0
	r.playInfoChanged()
}

// fail ends playback because of a problem.
func (r *Receiver) fail(problem yxc.PlayError) {
	r.changed("netusb", "play_error", int(problem))
	r.stopPlayer()
}

// finish goes on after the end of an item.
func (r *Receiver) finish() {
	if r.player.item.pushed {
		r.finishPushed()
		return
	}
	if r.player.repeat != "one" && !r.skip(1) {
		r.stopPlayer()
		return
	}
	if r.player.repeat == "one" {
		r.playProgram(r.player.program)
	}
}

// skip moves within the tracks of a built-in source. It returns false at the end.
func (r *Receiver) skip(by int) bool {
	p := r.player.program
	index := p.index + by
	if r.player.repeat == "all" {
		index = (index + len(p.items)) % len(p.items)
	}
	if index < 0 || index >= len(p.items) {
		return false
	}
	p.index = index
	r.playProgram(p)
	return true
}

func (r *Receiver) getPlayInfo(arguments) (answer, yxc.Code) {
	if r.player.input == yxc.InputMCLink {
		return r.linkedPlayInfo(), codeOK
	}
	return r.ownPlayInfo(), codeOK
}

// playInfo is getPlayInfo of a player that does nothing.
func (r *Receiver) playInfo() answer {
	return answer{
		"input": r.player.input, "playback": "stop", "repeat": r.player.repeat, "shuffle": r.player.shuffle,
		"repeat_available": []string{"off"}, "shuffle_available": []string{"off"},
		"play_time": unknownPlayTime, "total_time": 0, "artist": "", "album": "", "track": "",
		"albumart_url": "", "albumart_id": r.player.artID, "usb_devicetype": "unknown",
		"auto_stopped": false, "attribute": 0,
	}
}

func (r *Receiver) ownPlayInfo() answer {
	info, it := r.playInfo(), r.player.item
	if it == nil || it.input != r.player.input {
		return info
	}
	info["artist"], info["album"], info["track"] = it.artist, it.album, it.title
	info["albumart_url"], info["attribute"] = it.art, it.attributes()
	info["total_time"] = int(it.duration.Seconds())
	if it.attributes()&yxc.CanRepeat != 0 {
		info["repeat_available"] = repeatModes
		info["shuffle_available"] = shuffleModes
	}
	switch r.player.status {
	case stopped:
	case paused:
		info["playback"] = "pause"
		info["play_time"] = int(r.position().Seconds())
	default:
		info["playback"] = "play"
		info["play_time"] = int(r.position().Seconds())
	}
	return info
}

func (r *Receiver) setPlayback(args arguments) (answer, yxc.Code) {
	command := args.Get("playback")
	it := r.player.item
	switch command {
	case "play", "stop", "pause", "play_pause", "previous", "next":
	default:
		return nil, yxc.CodeInvalidParameter
	}
	// A client can't control the leader's music.
	if it == nil || it.input != r.player.input || !r.heardAnywhere() {
		return nil, yxc.CodeGuarded
	}
	if command == "play_pause" {
		command = "play"
		if r.player.status == playing {
			command = "pause"
		}
	}
	return nil, r.runPlayback(command)
}

func (r *Receiver) heardAnywhere() bool {
	for _, z := range r.zones {
		if r.source(z) == r.player.input {
			return true
		}
	}
	return false
}

func (r *Receiver) runPlayback(command string) yxc.Code {
	switch command {
	case "play":
		r.play()
		return codeOK
	case "stop":
		r.stopPlayer()
		return codeOK
	case "pause":
		if !r.canPause() {
			return yxc.CodeGuarded
		}
		r.pausePlayer()
		return codeOK
	default:
		by := 1
		if command == "previous" {
			by = -1
		}
		if r.player.item.pushed || r.player.item.duration == 0 || !r.skip(by) {
			return yxc.CodeGuarded
		}
		return codeOK
	}
}

// play starts the current item again, or goes on after a pause.
func (r *Receiver) play() {
	switch r.player.status {
	case paused:
		r.resume()
	case stopped:
		r.start(r.player.item, 0)
		if !r.player.item.pushed {
			r.startClock()
		}
	}
}

// resume goes on after a pause.
func (r *Receiver) resume() {
	if r.player.item.pushed && r.quirks.RestartOnResume {
		r.start(r.player.item, 0)
		return
	}
	r.startClock()
}

func (r *Receiver) canPause() bool {
	it := r.player.item
	if r.player.status != playing || it.attributes()&yxc.CanPause == 0 {
		return false
	}
	return !it.pushed || !r.quirks.RefusePause
}

var (
	repeatModes  = []string{"off", "one", "all"}
	shuffleModes = []string{"off", "on"}
)

func (r *Receiver) toggleRepeat(arguments) (answer, yxc.Code) {
	return nil, r.toggle(&r.player.repeat, repeatModes, yxc.CanRepeat)
}

// toggleShuffle changes only the setting. The order of the made-up tracks stays the same.
func (r *Receiver) toggleShuffle(arguments) (answer, yxc.Code) {
	return nil, r.toggle(&r.player.shuffle, shuffleModes, yxc.CanShuffle)
}

func (r *Receiver) toggle(setting *string, modes []string, attribute int) yxc.Code {
	it := r.player.item
	if it == nil || it.input != r.player.input || it.attributes()&attribute == 0 {
		return yxc.CodeGuarded
	}
	for i, mode := range modes {
		if mode == *setting {
			*setting = modes[(i+1)%len(modes)]
			break
		}
	}
	r.playInfoChanged()
	return codeOK
}
