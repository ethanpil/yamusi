-- Playlists that people make. IDs are never used twice (AUTOINCREMENT), because schedules and other
-- apps keep them.

CREATE TABLE playlists (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL,
    sort_key   TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

CREATE INDEX playlists_by_name ON playlists (sort_key);

-- Positions have wide gaps, so that moving a song writes one row.
CREATE TABLE playlist_entries (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    playlist_id INTEGER NOT NULL REFERENCES playlists (id) ON DELETE CASCADE,
    position    INTEGER NOT NULL,
    track_id    INTEGER NOT NULL -- in tracks or lost_tracks
) STRICT;

CREATE INDEX playlist_entries_order ON playlist_entries (playlist_id, position, id, track_id);
CREATE INDEX playlist_entries_track ON playlist_entries (track_id);

-- Songs in playlists whose music folder was removed. If the file comes back in any music folder, it
-- gets its old ID again, and the playlists are whole.
CREATE TABLE lost_tracks (
    id           INTEGER PRIMARY KEY, -- the one it had in tracks
    content_key  BLOB NOT NULL,       -- as in tracks
    music_folder TEXT NOT NULL,       -- full path on the server
    path         TEXT NOT NULL,       -- as in tracks
    title        TEXT NOT NULL,
    artist       TEXT NOT NULL,
    album        TEXT NOT NULL,
    duration     REAL NOT NULL        -- seconds
) STRICT;

CREATE INDEX lost_tracks_content ON lost_tracks (content_key);
