package model

import "time"

// IDs of the playlists that yamusi fills by itself. Those that people make have a number.
const (
	PlaylistFavorites      = "favorites"
	PlaylistRecentlyAdded  = "recently-added"
	PlaylistRecentlyPlayed = "recently-played"
	PlaylistMostPlayed     = "most-played"
)

// Playlist is a list of songs.
type Playlist struct {
	ID   string `json:"id" doc:"A number, or favorites, recently-added, recently-played, or most-played"`
	Name string `json:"name"`
	// Automatic playlists fill themselves, and can't be changed.
	Automatic  bool `json:"automatic"`
	TrackCount int  `json:"trackCount" doc:"Including missing songs"`
	// MissingCount leaves out songs that are only on a share that is disconnected.
	MissingCount int      `json:"missingCount" doc:"Songs whose files are gone, or that aren't in the library anymore"`
	Duration     float64  `json:"duration" doc:"Seconds, without missing songs"`
	ArtURLs      []string `json:"artUrls" doc:"Up to 4 covers of different albums"`
	// UpdatedAt is when people last changed it.
	UpdatedAt *time.Time `json:"updatedAt,omitempty" doc:"Not for automatic ones"`
}

// PlaylistAddition is a playlist after songs were added.
type PlaylistAddition struct {
	Playlist
	AddedCount int `json:"addedCount" doc:"How many songs were added"`
}

// PlaylistEntry is one song of a playlist. The same song can be there twice, so the ID is the entry's.
type PlaylistEntry struct {
	ID    string `json:"id"`
	Track Track  `json:"track"`
}

// PlaylistImport tells what became of an imported file.
type PlaylistImport struct {
	Playlist *Playlist `json:"playlist,omitempty" doc:"The new playlist. Missing if no song was found"`
	Found    int       `json:"found"`
	// NotFound and Stations hold the first entries. The totals count all of them.
	NotFound      []ImportEntry `json:"notFound" doc:"Songs that aren't in the library, 500 at most"`
	NotFoundTotal int           `json:"notFoundTotal"`
	Stations      []ImportEntry `json:"stations" doc:"Internet addresses, which playlists can't have, 500 at most"`
	StationsTotal int           `json:"stationsTotal"`
}

// ImportEntry is an entry of an imported file.
type ImportEntry struct {
	Line     int    `json:"line" doc:"In the file, from 1"`
	Location string `json:"location" doc:"The path or address in the file"`
	Title    string `json:"title,omitempty" doc:"As the file has it, often with the artist"`
}
