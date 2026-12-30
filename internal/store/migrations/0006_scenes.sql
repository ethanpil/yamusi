-- Scenes: zones with their volumes, and what starts there.

CREATE TABLE scenes (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    icon       TEXT NOT NULL,
    item       TEXT NOT NULL, -- JSON of model.PlayItem, empty to leave the music alone
    item_name  TEXT NOT NULL, -- what the item was called last, because receivers can be off and songs can go
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE scene_zones (
    scene_id TEXT NOT NULL REFERENCES scenes (id) ON DELETE CASCADE,
    zone_id  TEXT NOT NULL REFERENCES zones (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    turn_off INTEGER NOT NULL CHECK (turn_off IN (0, 1)),
    volume   INTEGER CHECK (volume BETWEEN 0 AND 100), -- percent, NULL to leave it alone
    PRIMARY KEY (scene_id, zone_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX scene_zones_zone ON scene_zones (zone_id);

-- A restored backup can know songs that aren't in the library yet. They wait in lost_tracks, with these, and come back
-- when a scan finds their files.

CREATE TABLE lost_favorites (
    track_id INTEGER PRIMARY KEY REFERENCES lost_tracks (id) ON DELETE CASCADE,
    added_at INTEGER NOT NULL
) STRICT;

CREATE TABLE lost_plays (
    track_id       INTEGER PRIMARY KEY REFERENCES lost_tracks (id) ON DELETE CASCADE,
    count          INTEGER NOT NULL,
    last_played_at INTEGER NOT NULL
) STRICT;
