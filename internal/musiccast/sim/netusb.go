package sim

import (
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

// pageSize is the most entries that receivers list at a time.
const pageSize = 8

// playIn plays something of a built-in source in a zone, which changes the zone's input.
func (r *Receiver) playIn(z *zone, p *program) yxc.Code {
	if !z.features.HasInput(p.items[p.index].input) {
		return yxc.CodeInvalidParameter
	}
	if !z.on || r.inParty(z) {
		return yxc.CodeGuarded
	}
	r.selectInput(z, p.items[p.index].input, false)
	r.playProgram(p)
	return codeOK
}

// playTarget reads the zone of setListControl and the like, which is Main unless the request says
// otherwise. Presets and recent items need a zone.
func (r *Receiver) playTarget(args arguments) *zone {
	if id := args.Get("zone"); id != "" {
		return r.zone(id)
	}
	return r.mainZone()
}

func (r *Receiver) getPresets(arguments) (answer, yxc.Code) {
	list := make([]answer, len(r.stored.presets))
	for i, preset := range r.stored.presets {
		if preset == nil {
			list[i] = answer{"input": "unknown", "text": ""}
			continue
		}
		list[i] = answer{"input": preset.input, "text": preset.title}
	}
	return answer{"preset_info": list, "func_list": []string{}}, codeOK
}

func (r *Receiver) recallPreset(args arguments) (answer, yxc.Code) {
	num, ok := args.number("num")
	z := r.zone(args.Get("zone"))
	if z == nil || !ok || num < 1 || num > len(r.stored.presets) {
		return nil, yxc.CodeInvalidParameter
	}
	preset := r.stored.presets[num-1]
	if preset == nil {
		r.presetResult("recall", num, "empty")
		return nil, codeOK
	}
	code := r.playIn(z, programOf(*preset))
	if code == codeOK {
		r.presetResult("recall", num, "success")
	}
	return nil, code
}

func (r *Receiver) presetResult(kind string, num int, result string) {
	r.changed("netusb", "preset_control", answer{"type": kind, "num": num, "result": result})
}

// storePreset accepts everything at first, like real receivers, and reports the result as an event.
func (r *Receiver) storePreset(args arguments) (answer, yxc.Code) {
	num, ok := args.number("num")
	if !ok || num < 1 || num > len(r.stored.presets) {
		return nil, yxc.CodeInvalidParameter
	}
	it := r.player.item
	if it == nil || it.pushed || it.input != r.player.input || r.quirks.IgnoreStore {
		r.presetResult("store", num, "error")
		return nil, codeOK
	}
	r.stored.presets[num-1] = it
	r.changed("netusb", "preset_info_updated", true)
	r.presetResult("store", num, "success")
	return nil, codeOK
}

func (r *Receiver) getRecentItems(arguments) (answer, yxc.Code) {
	list := make([]answer, len(r.stored.recent))
	for i, it := range r.stored.recent {
		if it == nil {
			list[i] = answer{"input": "unknown", "text": "", "albumart_url": "", "play_count": 0, "attribute": 0}
			continue
		}
		list[i] = answer{"input": it.input, "text": it.title, "albumart_url": it.art,
			"play_count": r.stored.playCount[it.input+"/"+it.title], "attribute": 0}
	}
	return answer{"recent_info": list}, codeOK
}

func (r *Receiver) recallRecentItem(args arguments) (answer, yxc.Code) {
	num, ok := args.number("num")
	z := r.zone(args.Get("zone"))
	if z == nil || !ok || num < 1 || num > len(r.stored.recent) || r.stored.recent[num-1] == nil {
		return nil, yxc.CodeInvalidParameter
	}
	return nil, r.playIn(z, programOf(*r.stored.recent[num-1]))
}

// currentMenu returns the folder that is open in an input's menu.
func (r *Receiver) currentMenu(input string) folder {
	open := menuOf(input)
	for _, index := range r.menus[input] {
		open = open.entries[index]
	}
	return open
}

func (r *Receiver) getList(args arguments) (answer, yxc.Code) {
	input := args.Get("input")
	index, okIndex := args.number("index")
	size, okSize := args.number("size")
	if !r.features.IsNetUSB(input) || !okIndex || !okSize || index < 0 || index%pageSize != 0 || size < 1 || size > pageSize {
		return nil, yxc.CodeInvalidParameter
	}
	r.listed = input
	open := r.currentMenu(input)
	entries, playingIndex := []answer{}, -1
	for i, entry := range open.entries {
		if entry.plays != nil && r.player.status == playing && !r.player.item.pushed && r.player.item.title == entry.name {
			playingIndex = i
		}
		if i >= index && i < index+size {
			entries = append(entries, entry.describe())
		}
	}
	return answer{
		"input": input, "menu_layer": len(r.menus[input]), "max_line": len(open.entries), "index": index,
		"playing_index": playingIndex, "menu_name": open.name, "list_info": entries,
	}, codeOK
}

func (f folder) describe() answer {
	out := answer{"text": f.name, "subtexts": []string{}, "thumbnail": "", "attribute": yxc.ItemCanOpen}
	if f.plays != nil {
		out["subtexts"] = []string{f.plays.artist}
		out["thumbnail"], out["attribute"] = f.plays.art, yxc.ItemCanPlay
	}
	return out
}

func (r *Receiver) controlList(args arguments) (answer, yxc.Code) {
	if id := args.Get("list_id"); id != "" && id != "main" {
		return nil, yxc.CodeInvalidParameter
	}
	if r.listed == "" {
		return nil, yxc.CodeGuarded
	}
	path, open := r.menus[r.listed], r.currentMenu(r.listed)
	if args.Get("type") == "return" {
		if len(path) == 0 {
			return nil, yxc.CodeGuarded
		}
		r.menus[r.listed] = path[:len(path)-1]
		r.changed("netusb", "list_info_updated", true)
		return nil, codeOK
	}
	index, ok := args.number("index")
	if !ok || index < 0 || index >= len(open.entries) {
		return nil, yxc.CodeInvalidParameter
	}
	switch args.Get("type") {
	case "select":
		if open.entries[index].plays != nil {
			return nil, yxc.CodeGuarded
		}
		r.menus[r.listed] = append(path[:len(path):len(path)], index)
		r.changed("netusb", "list_info_updated", true)
		return nil, codeOK
	case "play":
		return nil, r.playEntry(r.playTarget(args), open, index)
	default:
		return nil, yxc.CodeInvalidParameter
	}
}

// playEntry plays an entry and then the rest of its folder.
func (r *Receiver) playEntry(z *zone, open folder, index int) yxc.Code {
	if z == nil {
		return yxc.CodeInvalidParameter
	}
	if open.entries[index].plays == nil {
		return yxc.CodeGuarded
	}
	p := &program{index: index}
	for _, entry := range open.entries {
		p.items = append(p.items, *entry.plays)
	}
	return r.playIn(z, p)
}

func (r *Receiver) getPlaylistNames(arguments) (answer, yxc.Code) {
	names := []string{}
	for _, p := range r.stored.playlists {
		names = append(names, p.name)
	}
	return answer{"name_list": names}, codeOK
}

// playlist returns the one that bank says. Banks count from 1.
func (r *Receiver) playlist(args arguments) *playlist {
	bank, ok := args.number("bank")
	if !ok || bank < 1 || bank > len(r.stored.playlists) {
		return nil
	}
	return &r.stored.playlists[bank-1]
}

func (r *Receiver) getPlaylist(args arguments) (answer, yxc.Code) {
	p := r.playlist(args)
	index, ok := args.number("index")
	if p == nil || !ok || index < 0 {
		return nil, yxc.CodeInvalidParameter
	}
	page := []answer{}
	for i := index; i < min(index+pageSize, len(p.tracks)); i++ {
		it := p.tracks[i]
		page = append(page, answer{"input": it.input, "text": it.title, "thumbnail": it.art, "attribute": 0})
	}
	return answer{"max_line": len(p.tracks), "index": index, "track_info": page}, codeOK
}

func (r *Receiver) managePlaylist(args arguments) (answer, yxc.Code) {
	p, z := r.playlist(args), r.playTarget(args)
	index, ok := args.number("index")
	if p == nil || z == nil || args.Get("type") != "play" || !ok || index < 0 || index >= len(p.tracks) {
		return nil, yxc.CodeInvalidParameter
	}
	return nil, r.playIn(z, &program{items: p.tracks, index: index})
}
