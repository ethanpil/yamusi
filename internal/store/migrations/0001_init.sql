-- Times are Unix milliseconds. STRICT makes SQLite refuse values of the wrong type.

CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL -- JSON
) STRICT, WITHOUT ROWID;

CREATE TABLE login_sessions (
    token_hash BLOB PRIMARY KEY, -- SHA-256
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;

CREATE TABLE api_tokens (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    token_hash   BLOB NOT NULL UNIQUE, -- SHA-256
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER
) STRICT;

CREATE TABLE receivers (
    id       TEXT PRIMARY KEY,         -- lowercase device_id
    name     TEXT NOT NULL DEFAULT '', -- chosen by people, empty for the default
    icon     TEXT NOT NULL DEFAULT '',
    model    TEXT NOT NULL,
    host     TEXT NOT NULL,
    firmware TEXT NOT NULL,
    features TEXT NOT NULL DEFAULT '', -- last getFeatures report, for when the receiver is offline
    added_at INTEGER NOT NULL
) STRICT;

CREATE TABLE zones (
    id              TEXT PRIMARY KEY,         -- <receiver id>.<key>
    receiver_id     TEXT NOT NULL REFERENCES receivers (id) ON DELETE CASCADE,
    key             TEXT NOT NULL,
    reported_name   TEXT NOT NULL,            -- what the receiver calls it
    name            TEXT NOT NULL DEFAULT '', -- chosen by people, empty for the default
    max_volume      INTEGER NOT NULL DEFAULT 100 CHECK (max_volume BETWEEN 1 AND 100),
    announce_volume INTEGER NOT NULL DEFAULT 30 CHECK (announce_volume BETWEEN 1 AND 100),
    do_not_disturb  INTEGER NOT NULL DEFAULT 0 CHECK (do_not_disturb IN (0, 1)),
    UNIQUE (receiver_id, key)
) STRICT;

CREATE TABLE zone_groups (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    icon       TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
) STRICT;

CREATE TABLE zone_group_members (
    group_id TEXT NOT NULL REFERENCES zone_groups (id) ON DELETE CASCADE,
    zone_id  TEXT NOT NULL REFERENCES zones (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    PRIMARY KEY (group_id, zone_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX zone_group_members_zone ON zone_group_members (zone_id);
