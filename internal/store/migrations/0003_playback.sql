-- Queues that play or are paused, and those that gave way to something else and can be resumed. The
-- player reads all of them at the start. The songs have a table of their own: the state is written
-- every few seconds, because it has the position, and SQLite always writes whole rows.

CREATE TABLE playback (
    id         TEXT PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('stream', 'resumable')),
    state      TEXT NOT NULL,              -- JSON of internal/player
    updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE playback_queue (
    playback_id TEXT PRIMARY KEY REFERENCES playback (id) ON DELETE CASCADE,
    songs       TEXT NOT NULL              -- JSON of internal/player
) STRICT;
