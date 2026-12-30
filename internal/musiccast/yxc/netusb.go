package yxc

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Commands for SetPlayback.
const (
	PlaybackPlay     = "play"
	PlaybackStop     = "stop"
	PlaybackPause    = "pause"
	PlaybackToggle   = "play_pause"
	PlaybackPrevious = "previous"
	PlaybackNext     = "next"
)

// Bits of PlayInfo.Attribute that say what works for the current item.
const (
	CanPlay     = 1 << 0
	CanStop     = 1 << 1
	CanPause    = 1 << 2
	CanPrevious = 1 << 3
	CanNext     = 1 << 4
	CanRepeat   = 1 << 7
	CanShuffle  = 1 << 8
	// IsPushed marks music that a controller sent through AVTransport.
	IsPushed = 1 << 14
	CanLink  = 1 << 24
)

// Bits of ListItem.Attribute.
const (
	ItemCanOpen = 1 << 1
	ItemCanPlay = 1 << 2
)

const (
	// noPlayTime is what play_time holds when the position is unknown.
	noPlayTime = -60000
	// pageSize is the most entries that a receiver lists at a time.
	pageSize = 8
	// maxPlaylistSize bounds the pages read from a receiver that miscounts. Known ones hold 200.
	maxPlaylistSize = 1000
)

// PlayInfo is what the network and USB player does. The text can be left over from the last item
// while it is stopped.
type PlayInfo struct {
	Input string `json:"input"`
	// Playback is "play", "stop", "pause", "fast_reverse", or "fast_forward".
	Playback         string   `json:"playback"`
	Repeat           string   `json:"repeat"`
	Shuffle          string   `json:"shuffle"`
	RepeatAvailable  []string `json:"repeat_available"`
	ShuffleAvailable []string `json:"shuffle_available"`
	// PlayTime and TotalTime are in seconds. Position and Duration tell whether they are known.
	PlayTime  int    `json:"play_time"`
	TotalTime int    `json:"total_time"`
	Artist    string `json:"artist"`
	Album     string `json:"album"`
	Track     string `json:"track"`
	// ArtRef is an address for Client.ArtURL. ArtID changes with the picture.
	ArtRef      string `json:"albumart_url"`
	ArtID       int    `json:"albumart_id"`
	AutoStopped bool   `json:"auto_stopped"`
	Attribute   int    `json:"attribute"`
}

// Can reports whether all bits of an attribute, such as CanPause, are set.
func (p *PlayInfo) Can(attribute int) bool { return p.Attribute&attribute == attribute }

// Position returns how far the item has played, or false if the receiver doesn't know.
func (p *PlayInfo) Position() (time.Duration, bool) {
	if p.PlayTime <= noPlayTime {
		return 0, false
	}
	return time.Duration(p.PlayTime) * time.Second, true
}

// Duration returns the length of the item, or false if the receiver doesn't know.
func (p *PlayInfo) Duration() (time.Duration, bool) {
	return time.Duration(p.TotalTime) * time.Second, p.TotalTime > 0
}

// Preset is a stored station, playlist, or other item of the network player.
type Preset struct {
	// Num is the number to recall it with. The first one is 1.
	Num   int    `json:"-"`
	Input string `json:"input"`
	Text  string `json:"text"`
}

// RecentItem is something that the network player played.
type RecentItem struct {
	// Num is the number to recall it with. The first one is 1.
	Num       int    `json:"-"`
	Input     string `json:"input"`
	Text      string `json:"text"`
	ArtRef    string `json:"albumart_url"`
	PlayCount int    `json:"play_count"`
}

// List is one page of the menu of a network or USB input.
type List struct {
	Input string `json:"input"`
	// Layer is 0 at the top.
	Layer int `json:"menu_layer"`
	Total int `json:"max_line"`
	Index int `json:"index"`
	// PlayingIndex is -1 when nothing in the list plays.
	PlayingIndex int        `json:"playing_index"`
	Name         string     `json:"menu_name"`
	Items        []ListItem `json:"list_info"`
}

// ListItem is an entry of a menu.
type ListItem struct {
	Text      string   `json:"text"`
	Subtexts  []string `json:"subtexts"`
	ArtRef    string   `json:"thumbnail"`
	Attribute int      `json:"attribute"`
}

// CanOpen reports whether SelectListItem works for the entry.
func (i ListItem) CanOpen() bool { return i.Attribute&ItemCanOpen != 0 }

// CanPlay reports whether PlayListItem works for the entry.
func (i ListItem) CanPlay() bool { return i.Attribute&ItemCanPlay != 0 }

// MCPlaylist is one of the playlists that Yamaha's app stores in the receiver.
type MCPlaylist struct {
	// Bank is the number to read and play it with. The first one is 1.
	Bank int
	Name string
}

// MCTrack is an entry of an MCPlaylist.
type MCTrack struct {
	Input  string `json:"input"`
	Text   string `json:"text"`
	ArtRef string `json:"thumbnail"`
}

// GetPlayInfo returns what the network and USB player does.
func (c *Client) GetPlayInfo(ctx context.Context) (*PlayInfo, error) {
	info := PlayInfo{PlayTime: noPlayTime}
	if err := c.get(ctx, "netusb/getPlayInfo", "", &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// SetPlayback controls the network and USB player, for example with PlaybackPause.
func (c *Client) SetPlayback(ctx context.Context, command string) error {
	return c.set(ctx, "netusb/setPlayback", params("playback", command))
}

// ToggleRepeat goes to the next repeat mode.
func (c *Client) ToggleRepeat(ctx context.Context) error {
	return c.set(ctx, "netusb/toggleRepeat", "")
}

// ToggleShuffle goes to the next shuffle mode.
func (c *Client) ToggleShuffle(ctx context.Context) error {
	return c.set(ctx, "netusb/toggleShuffle", "")
}

// GetPresets returns the presets of the network player, without the empty numbers.
func (c *Client) GetPresets(ctx context.Context) ([]Preset, error) {
	var answer struct {
		Presets []Preset `json:"preset_info"`
	}
	if err := c.get(ctx, "netusb/getPresetInfo", "", &answer); err != nil {
		return nil, err
	}
	stored := make([]Preset, 0, len(answer.Presets))
	for i, preset := range answer.Presets {
		if isEmptySlot(preset.Input) {
			continue
		}
		preset.Num = i + 1
		stored = append(stored, preset)
	}
	return stored, nil
}

// RecallPreset plays a preset in a zone, which switches the zone's input.
func (c *Client) RecallPreset(ctx context.Context, zone string, num int) error {
	return c.setInZone(ctx, zone, "netusb/recallPreset", "num", strconv.Itoa(num))
}

// StorePreset stores what plays now under a number. Success only means that the receiver tries: the
// result arrives as NetUSBEvent.PresetControl.
func (c *Client) StorePreset(ctx context.Context, num int) error {
	return c.set(ctx, "netusb/storePreset", number("num", num))
}

// GetRecentItems returns what the network player played lately, without the empty numbers.
func (c *Client) GetRecentItems(ctx context.Context) ([]RecentItem, error) {
	var answer struct {
		Items []RecentItem `json:"recent_info"`
	}
	if err := c.get(ctx, "netusb/getRecentInfo", "", &answer); err != nil {
		return nil, err
	}
	played := make([]RecentItem, 0, len(answer.Items))
	for i, item := range answer.Items {
		if isEmptySlot(item.Input) {
			continue
		}
		item.Num = i + 1
		played = append(played, item)
	}
	return played, nil
}

// RecallRecentItem plays a recent item in a zone, which switches the zone's input.
func (c *Client) RecallRecentItem(ctx context.Context, zone string, num int) error {
	return c.setInZone(ctx, zone, "netusb/recallRecentItem", "num", strconv.Itoa(num))
}

// GetList returns the page of an input's menu that holds the entry at index, at most 8 entries. The
// receiver keeps one position in the menu for everybody. A long list can take half a minute, and all
// other requests to the receiver wait for it.
func (c *Client) GetList(ctx context.Context, input string, index int) (*List, error) {
	if index < 0 {
		return nil, fmt.Errorf("netusb/getListInfo: %d comes before the start of the list", index)
	}
	list := List{PlayingIndex: -1}
	err := c.call(ctx, request{
		endpoint: "netusb/getListInfo",
		query: params(
			"input", input,
			"index", strconv.Itoa(index-index%pageSize),
			"size", strconv.Itoa(pageSize),
			"lang", "en"),
		patience: listFactor,
	}, &list)
	if err != nil {
		return nil, err
	}
	return &list, nil
}

// OpenListItem goes into the entry at index of the current menu. Call GetList before opening the next
// one, or the receiver may refuse.
func (c *Client) OpenListItem(ctx context.Context, index int) error {
	return c.controlList(ctx, "type", "select", "index", strconv.Itoa(index))
}

// PlayListItem plays the entry at index of the current menu in a zone, which switches the zone's
// input.
func (c *Client) PlayListItem(ctx context.Context, zone string, index int) error {
	if _, err := zonePath(zone, "setListControl"); err != nil {
		return err
	}
	return c.controlList(ctx, "type", "play", "index", strconv.Itoa(index), "zone", zone)
}

// CloseList goes back up one level in the current menu.
func (c *Client) CloseList(ctx context.Context) error {
	return c.controlList(ctx, "type", "return")
}

func (c *Client) controlList(ctx context.Context, pairs ...string) error {
	query := params(append([]string{"list_id", "main"}, pairs...)...)
	return c.call(ctx, request{endpoint: "netusb/setListControl", query: query, patience: slowFactor}, nil)
}

// GetMCPlaylists returns the playlists stored in the receiver. The specification leaves out the
// playlist endpoints. These are from aiomusiccast and node-red-contrib-musiccast.
func (c *Client) GetMCPlaylists(ctx context.Context) ([]MCPlaylist, error) {
	var answer struct {
		Names []string `json:"name_list"`
	}
	if err := c.get(ctx, "netusb/getMcPlaylistName", "", &answer); err != nil {
		return nil, err
	}
	playlists := make([]MCPlaylist, len(answer.Names))
	for i, name := range answer.Names {
		playlists[i] = MCPlaylist{Bank: i + 1, Name: strings.TrimSpace(name)}
	}
	return playlists, nil
}

// GetMCPlaylist returns all entries of a playlist. It takes one request for every 8 of them.
func (c *Client) GetMCPlaylist(ctx context.Context, bank int) ([]MCTrack, error) {
	var tracks []MCTrack
	for len(tracks) < maxPlaylistSize {
		var page struct {
			Total  int       `json:"max_line"`
			Tracks []MCTrack `json:"track_info"`
		}
		query := params("bank", strconv.Itoa(bank), "index", strconv.Itoa(len(tracks)))
		if err := c.get(ctx, "netusb/getMcPlaylist", query, &page); err != nil {
			return nil, err
		}
		tracks = append(tracks, page.Tracks...)
		if len(page.Tracks) == 0 || len(tracks) >= page.Total {
			break
		}
	}
	return tracks, nil
}

// PlayMCPlaylist plays a playlist in a zone, starting with the entry at index, which counts from 0.
func (c *Client) PlayMCPlaylist(ctx context.Context, zone string, bank, index int) error {
	if _, err := zonePath(zone, "manageMcPlaylist"); err != nil {
		return err
	}
	return c.set(ctx, "netusb/manageMcPlaylist",
		params("bank", strconv.Itoa(bank), "type", "play", "index", strconv.Itoa(index), "zone", zone))
}
