// Package model holds the types shared by yamusi's packages and its API.
package model

import "time"

// Zone features the UI can offer. They are the receiver's own func_list names, passed through.
// Unknown names must be kept and ignored.
const (
	FeaturePower  = "power"
	FeatureVolume = "volume"
	FeatureMute   = "mute"
)

// Receiver is one MusicCast device.
type Receiver struct {
	ID       string `json:"id"`
	Name     string `json:"name" doc:"Name shown to people. Defaults to the model"`
	Model    string `json:"model"`
	Host     string `json:"host"`
	Firmware string `json:"firmware"`
	Icon     string `json:"icon"`
	Online   bool   `json:"online"`
	// Problem explains, in plain words, why the receiver can't be used right now.
	Problem string `json:"problem,omitempty"`
	Zones   []Zone `json:"zones"`
}

// Zone is one output of a receiver.
type Zone struct {
	ID         string `json:"id"`
	ReceiverID string `json:"receiverId"`
	Key        string `json:"key" doc:"The receiver's own name: main, zone2, zone3, zone4"`
	Name       string `json:"name"`
	Music      bool   `json:"music" doc:"False for HDMI-only zones, which are left out of music, groups, and Everywhere"`
	// FollowsMain is true when network music reaches the zone only by following Main.
	FollowsMain    bool     `json:"followsMain"`
	Power          bool     `json:"power"`
	Volume         int      `json:"volume" minimum:"0" maximum:"100"`
	MaxVolume      int      `json:"maxVolume" minimum:"1" maximum:"100"`
	AnnounceVolume int      `json:"announceVolume" minimum:"1" maximum:"100"`
	DoNotDisturb   bool     `json:"doNotDisturb"`
	Muted          bool     `json:"muted"`
	Input          string   `json:"input" doc:"Input ID the zone is on now"`
	Inputs         []Input  `json:"inputs"`
	Features       []string `json:"features"`
	// SoundVersion changes with the values that the sound route returns. It is 0 if there are none.
	SoundVersion int64 `json:"soundVersion" doc:"Changes when the zone's sound settings do, so clients know when to fetch them again. 0 if it has none"`
	// StreamID names the stream the zone hears, or is empty.
	StreamID string `json:"streamId,omitempty"`
	// SleepAt is when the sleep timer turns the zone off.
	SleepAt *time.Time `json:"sleepAt,omitempty"`
	// SleepAfterSong is true if the zone hears the song to the end that plays at SleepAt.
	SleepAfterSong bool `json:"sleepAfterSong,omitempty" doc:"The zone goes off when the song ends that plays at sleepAt"`
}

// Input is a source a zone can select.
type Input struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Network  bool   `json:"network" doc:"True when it uses the receiver's one network player"`
	Linkable bool   `json:"linkable" doc:"True when it can be sent to other receivers"`
}

// PlayState is what a stream is doing.
type PlayState string

// Play states.
const (
	StatePlaying PlayState = "playing"
	StatePaused  PlayState = "paused"
	StateLoading PlayState = "loading"
	StateStopped PlayState = "stopped"
)

// Repeat modes.
const (
	RepeatOff = "off"
	RepeatAll = "all"
	RepeatOne = "one"
)

// Stream is one thing playing in one or more zones that hear it together.
type Stream struct {
	ID      string   `json:"id"`
	ZoneIDs []string `json:"zoneIds"`
	// Owned is true when yamusi plays it, and so has a queue. False for sources the receiver
	// plays by itself, such as HDMI or Spotify.
	Owned    bool       `json:"owned"`
	State    PlayState  `json:"state"`
	Now      NowPlaying `json:"now"`
	Position float64    `json:"position" doc:"Seconds, at the time in positionAt"`
	// PositionAt lets clients move the progress bar without polling.
	PositionAt time.Time  `json:"positionAt"`
	Queue      *QueueInfo `json:"queue,omitempty"`
	CanSeek    bool       `json:"canSeek"`
	CanSkip    bool       `json:"canSkip"`
	CanPause   bool       `json:"canPause"`
	// Shuffle and Repeat are for sources that receivers play by themselves. Yamusi's own have them in Queue.
	Shuffle string `json:"shuffle,omitempty" doc:"The receiver's own mode, such as off or on. Missing if there is a queue or it can't be changed"`
	Repeat  string `json:"repeat,omitempty" doc:"Like shuffle, such as off, one, or all"`
	// Tuner is set for a receiver's radio tuner.
	Tuner *TunerState `json:"tuner,omitempty"`
	Error string      `json:"error,omitempty"`
}

// NowPlaying describes the current item.
type NowPlaying struct {
	Kind      string  `json:"kind" enum:"track,station,input,service,announcement,none"`
	Title     string  `json:"title"`
	Artist    string  `json:"artist,omitempty"`
	Album     string  `json:"album,omitempty"`
	TrackID   string  `json:"trackId,omitempty"`
	AlbumID   string  `json:"albumId,omitempty"`
	StationID string  `json:"stationId,omitempty"`
	Input     string  `json:"input,omitempty"`
	ArtURL    string  `json:"artUrl,omitempty" doc:"Path on this server"`
	Duration  float64 `json:"duration,omitempty"`
}

// QueueInfo summarizes a queue. Fetch the items from the queue endpoint.
type QueueInfo struct {
	Length  int    `json:"length"`
	Index   int    `json:"index"`
	Shuffle bool   `json:"shuffle"`
	Repeat  string `json:"repeat" enum:"off,all,one"`
	// Version changes when the items change, so clients know when to fetch them again.
	Version int64  `json:"version"`
	From    string `json:"from,omitempty" doc:"What the queue was started from, for display"`
	// RestDuration leaves out songs that can't be reached.
	RestDuration *float64 `json:"restDuration,omitempty" doc:"Length of the songs after the current one, in seconds. Missing until it is known"`
}

// QueueItem is one entry of a queue. ID is unique within the queue.
type QueueItem struct {
	ID    string `json:"id"`
	Track Track  `json:"track"`
}

// Resumable is a queue that gave way to something else.
type Resumable struct {
	ID      string     `json:"id"`
	ZoneIDs []string   `json:"zoneIds"`
	Now     NowPlaying `json:"now"`
	At      time.Time  `json:"at"`
	Reason  string     `json:"reason"`
}

// State is the live picture of the house.
type State struct {
	Receivers []Receiver  `json:"receivers"`
	Groups    []Group     `json:"groups"`
	Streams   []Stream    `json:"streams"`
	Resumable []Resumable `json:"resumable"`
	Notices   []Notice    `json:"notices"`
	// Test is set during a receiver test. Then, nobody can control the zones.
	Test *TestState `json:"test,omitempty" doc:"Set during a receiver test, when nobody can control the zones"`
}

// Group is a saved set of zones.
type Group struct {
	ID      string   `json:"id"`
	Name    string   `json:"name" minLength:"1" maxLength:"60"`
	Icon    string   `json:"icon"`
	ZoneIDs []string `json:"zoneIds" minItems:"1"`
}

// Notice is something people should know, such as a skipped schedule.
type Notice struct {
	ID    string    `json:"id"`
	Level string    `json:"level" enum:"info,warning,error"`
	Text  string    `json:"text"`
	At    time.Time `json:"at"`
}

// PlayItem names anything that can be played, by schedules and scenes too.
type PlayItem struct {
	Kind string `json:"kind" enum:"track,album,artist,genre,folder,playlist,station,input,tuner,preset,announcement"`
	// ID is the item's ID. For a folder it is the folder ID, for an input the input ID, and for a
	// preset <receiver ID>:<number>. For a tuner it is <receiver ID>:fm:88500 with the frequency in kHz,
	// <receiver ID>:fm, or <receiver ID>:preset:<number>.
	ID string `json:"id" minLength:"1"`
	// StartTrackID starts at that track instead of the first.
	StartTrackID string `json:"startTrackId,omitempty"`
	// StartEntryID starts at that entry of a playlist, which can have a song twice.
	StartEntryID string `json:"startEntryId,omitempty" doc:"For playlists, instead of startTrackId"`
	Shuffle      bool   `json:"shuffle,omitempty"`
	// Sort is the order of the playlist "songs".
	Sort string `json:"sort,omitempty" enum:"title,artist,album,added" doc:"Only for the playlist songs. By title if empty"`
}

// ConflictOption is one way to go on.
type ConflictOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// ZoneIDs is the selection this option acts on.
	ZoneIDs []string `json:"zoneIds"`
}

// Kinds of conflicts. The table in docs/design.md explains them.
const (
	// ConflictShared: unselected zones would change, such as those that share the network player.
	ConflictShared = "shared"
	// ConflictNeedsMain: a selected zone can play this only together with Main.
	ConflictNeedsMain = "needs_main"
	// ConflictFollows: unselected zones can't go on without a zone that is to be stopped.
	ConflictFollows = "follows"
	// ConflictUnreachable: some selected zones can't play this.
	ConflictUnreachable = "unreachable"
	// ConflictPaused: a zone's partners are paused on the same music.
	ConflictPaused = "paused"
	// ConflictTogether: unselected zones hear the music that is to be skipped or paused.
	ConflictTogether = "together"
	// ConflictSilent: a station that is to be saved doesn't answer. No zone changes.
	ConflictSilent = "silent"
	// ConflictRepeated: a playlist has some of the songs that are to be added. No zone changes.
	ConflictRepeated = "repeated"
)

// Conflict says that a request would change zones that weren't asked for.
type Conflict struct {
	Kind    string           `json:"kind" doc:"shared, needs_main, follows, unreachable, paused, together, silent, or repeated. More can follow"`
	Title   string           `json:"title"`
	Body    string           `json:"body"`
	Options []ConflictOption `json:"options"`
}

// Error lets a conflict travel as an error until the API turns it into HTTP 409.
func (c *Conflict) Error() string { return c.Title }

// Track is one song in the library.
type Track struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Artist      string    `json:"artist"`
	ArtistID    string    `json:"artistId,omitempty"`
	AlbumArtist string    `json:"albumArtist,omitempty"`
	Album       string    `json:"album"`
	AlbumID     string    `json:"albumId,omitempty"`
	FolderID    string    `json:"folderId,omitempty" doc:"The folder with its file"`
	Genre       string    `json:"genre,omitempty"`
	Year        int       `json:"year,omitempty"`
	Disc        int       `json:"disc,omitempty"`
	Number      int       `json:"number,omitempty"`
	Duration    float64   `json:"duration"`
	Format      string    `json:"format" doc:"Lowercase codec name, such as flac or mp3"`
	SampleRate  int       `json:"sampleRate,omitempty"`
	BitDepth    int       `json:"bitDepth,omitempty"`
	Channels    int       `json:"channels,omitempty"`
	Bitrate     int       `json:"bitrate,omitempty" doc:"kbit/s"`
	ArtURL      string    `json:"artUrl,omitempty"`
	Favorite    bool      `json:"favorite"`
	AddedAt     time.Time `json:"addedAt"`
	// Missing is true while the file can't be reached, such as on a share that is disconnected.
	Missing bool `json:"missing,omitempty"`
}

// Album groups tracks.
type Album struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	ArtistID   string  `json:"artistId,omitempty"`
	Year       int     `json:"year,omitempty"`
	TrackCount int     `json:"trackCount"`
	Duration   float64 `json:"duration"`
	ArtURL     string  `json:"artUrl,omitempty"`
}

// Artist is an album artist or track artist.
type Artist struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	AlbumCount int    `json:"albumCount"`
	TrackCount int    `json:"trackCount"`
	ArtURL     string `json:"artUrl,omitempty"`
}

// Letter is where the names that start with it begin in a sorted list.
type Letter struct {
	Letter string `json:"letter" doc:"A capital letter of any script, # for numbers and symbols, or … for empty names"`
	Offset int    `json:"offset" doc:"The first item with this letter"`
}

// Genre is a genre with its size.
type Genre struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TrackCount int    `json:"trackCount"`
}

// Folder is a directory inside a music folder.
type Folder struct {
	ID         string `json:"id"`
	ParentID   string `json:"parentId,omitempty"`
	Name       string `json:"name"`
	TrackCount int    `json:"trackCount" doc:"Including subfolders"`
	ArtURL     string `json:"artUrl,omitempty"`
}

// MusicFolder is a directory with music that people added to the library.
type MusicFolder struct {
	ID         string `json:"id"`
	Path       string `json:"path" doc:"Full path on the server. Each byte that isn't UTF-8 is U+FFFD and two hexadecimal digits"`
	Name       string `json:"name"`
	Available  bool   `json:"available" doc:"False while the folder can't be read, such as on a share that is disconnected"`
	TrackCount int    `json:"trackCount"`
	// UnreadableCount also counts songs that the library knows from before they were damaged.
	UnreadableCount int `json:"unreadableCount" doc:"Files that the last scan couldn't read"`
}

// Reasons why a song can't be read.
const (
	UnreadableDamaged    = "damaged"    // Or it never was audio.
	UnreadableEmpty      = "empty"      // Nothing is in the file.
	UnreadablePermission = "permission" // Yamusi isn't allowed to open it.
	UnreadableSlow       = "slow"       // Reading it took too long.
	UnreadableWaiting    = "waiting"    // Slow files kept yamusi from trying.
	UnreadableFailed     = "failed"     // The disk or share reports an error.
)

// UnreadableSong is a file in a music folder that the last scan couldn't read.
type UnreadableSong struct {
	SourceID   string    `json:"sourceId" doc:"The music folder"`
	SourceName string    `json:"sourceName"`
	Path       string    `json:"path" doc:"Path in the music folder. Each byte that isn't UTF-8 is U+FFFD and two hexadecimal digits"`
	Name       string    `json:"name" doc:"The file's name to show"`
	Folder     string    `json:"folder" doc:"Path of its folder in the music folder, to show. Empty at the top"`
	Reason     string    `json:"reason" enum:"damaged,empty,permission,slow,waiting,failed" doc:"With damaged, the file may also be no audio. With waiting, slow files kept yamusi from trying"`
	TriedAt    time.Time `json:"triedAt" doc:"When yamusi last tried to read it"`
}

// AlbumDetail is an album with its tracks in order.
type AlbumDetail struct {
	Album  Album   `json:"album"`
	Tracks []Track `json:"tracks"`
}

// ArtistDetail is an artist with their own albums, oldest first.
type ArtistDetail struct {
	Artist Artist  `json:"artist"`
	Albums []Album `json:"albums"`
}

// FolderDetail is a folder and the way to it.
type FolderDetail struct {
	Folder  Folder   `json:"folder"`
	Parents []Folder `json:"parents" doc:"The folders that contain it, from the top"`
}

// SearchResult holds the best matches of each kind, best first.
type SearchResult struct {
	Artists       []Artist       `json:"artists"`
	Albums        []Album        `json:"albums"`
	Tracks        []Track        `json:"tracks"`
	Genres        []Genre        `json:"genres"`
	Folders       []FoundFolder  `json:"folders"`
	Playlists     []Playlist     `json:"playlists"`
	Stations      []Station      `json:"stations" doc:"Saved stations"`
	Inputs        []FoundInput   `json:"inputs" doc:"Inputs of all receivers that can be reached now, once per receiver"`
	Scenes        []Scene        `json:"scenes"`
	Schedules     []Schedule     `json:"schedules"`
	Announcements []Announcement `json:"announcements" doc:"Saved announcements"`
	Counts        SearchCounts   `json:"counts" doc:"How many there are of each kind, also beyond the lists"`
	Now           time.Time      `json:"now" doc:"The server's time in the time zone of the schedules"`
}

// SearchCounts says how many matches of each kind there are.
type SearchCounts struct {
	Artists       Count `json:"artists"`
	Albums        Count `json:"albums"`
	Tracks        Count `json:"tracks"`
	Genres        Count `json:"genres"`
	Folders       Count `json:"folders"`
	Playlists     Count `json:"playlists"`
	Stations      Count `json:"stations"`
	Inputs        Count `json:"inputs"`
	Scenes        Count `json:"scenes"`
	Schedules     Count `json:"schedules"`
	Announcements Count `json:"announcements"`
}

// Count is a number of matches. Counting ends early, because it would hold up the search in a large library.
type Count struct {
	Total int  `json:"total"`
	More  bool `json:"more" doc:"True if there are more than total, so show it as 1000+"`
}

// FoundFolder is a folder that a search found. Many are called "CD 1", so it has the name of the folder around it.
type FoundFolder struct {
	Folder
	ParentName string `json:"parentName,omitempty" doc:"The folder that contains it. Missing for a music folder"`
}

// FoundInput is an input that a search found, with its receiver.
type FoundInput struct {
	Input
	ReceiverID   string `json:"receiverId"`
	ReceiverName string `json:"receiverName"`
}

// Page is one page of a list.
type Page[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

// Settings are the general settings that people change while yamusi runs.
type Settings struct {
	ScanEvery string `json:"scanEvery" enum:"hourly,daily,weekly,monthly,manual" doc:"How often the whole library is checked. Local changes are noticed right away in any case"`
	OnlineArt bool   `json:"onlineArt" doc:"Look up missing album art on MusicBrainz and the Cover Art Archive"`
	// RadioSearch is on by default. Turning it off keeps yamusi from contacting Radio Browser.
	RadioSearch bool `json:"radioSearch" doc:"Search for stations with Radio Browser"`
}

// ScanProgress reports a library check while it runs, and its result afterward.
type ScanProgress struct {
	Running bool `json:"running"`
	Checked int  `json:"checked" doc:"Files looked at so far"`
	Total   int  `json:"total" doc:"Files to look at, or 0 while they are still being counted"`
	Added   int  `json:"added"`
	Updated int  `json:"updated"`
	Removed int  `json:"removed"`
	// StartedAt and FinishedAt are missing until they happen.
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Error      string     `json:"error,omitempty"`
}

// Topics that a Changed event can name.
const (
	TopicSettings  = "settings"
	TopicTokens    = "tokens"
	TopicLibrary   = "library" // Songs, pictures, or the list of music folders.
	TopicFavorites = "favorites"
	TopicPresets   = "presets" // Presets stored in receivers.
	TopicPlaylists = "playlists"
	TopicStations  = "stations"
	// TopicAnnouncements is about the saved ones.
	TopicAnnouncements = "announcements"
	TopicScenes        = "scenes"
	TopicSchedules     = "schedules"
	TopicReceiverTest  = "receiver-test"
)

// Changed tells clients that a list or setting they may have loaded is out of date.
type Changed struct {
	Topic string `json:"topic" doc:"What to fetch again, such as playlists"`
}
