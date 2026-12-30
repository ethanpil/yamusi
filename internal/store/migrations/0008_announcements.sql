-- Recordings to announce. Their files are in the directory "announcements" of the data directory.

CREATE TABLE announcements (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,    -- empty until somebody saves it, and then it is deleted soon
    file       TEXT NOT NULL,    -- the name in that directory
    duration   INTEGER NOT NULL, -- milliseconds
    created_at INTEGER NOT NULL
) STRICT;

-- What an announcement interrupted, until everything is back. It is only needed if yamusi stops in between.
CREATE TABLE interruptions (
    id    TEXT PRIMARY KEY,
    state TEXT NOT NULL -- JSON that only the player understands
) STRICT;
