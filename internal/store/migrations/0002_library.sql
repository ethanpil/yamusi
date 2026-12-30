-- The music library. IDs are never used twice (AUTOINCREMENT), because playlists, queues, and
-- other apps keep them. Columns named *_key are derived from names by library_text.go, and decide
-- order or identity. Counts leave out missing tracks.

CREATE TABLE music_folders (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    path      TEXT NOT NULL UNIQUE,
    name      TEXT NOT NULL,
    available INTEGER NOT NULL DEFAULT 1 CHECK (available IN (0, 1))
) STRICT;

CREATE TABLE directories (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    music_folder_id INTEGER NOT NULL REFERENCES music_folders (id) ON DELETE CASCADE,
    parent_id       INTEGER REFERENCES directories (id) ON DELETE CASCADE, -- NULL for a music folder
    path            TEXT NOT NULL,              -- inside the music folder, empty for itself
    name            TEXT NOT NULL,
    tree_key        TEXT NOT NULL,              -- starts with the parent's
    track_count     INTEGER NOT NULL DEFAULT 0, -- includes subdirectories
    UNIQUE (music_folder_id, path)
) STRICT;

CREATE INDEX directories_children ON directories (parent_id, tree_key);
CREATE INDEX directories_tree ON directories (music_folder_id, tree_key);

CREATE TABLE artists (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    key         TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    sort_key    TEXT NOT NULL,
    album_count INTEGER NOT NULL DEFAULT 0,
    track_count INTEGER NOT NULL DEFAULT 0, -- on their albums, and elsewhere
    main        INTEGER NOT NULL DEFAULT 0  -- 1 with albums or songs outside albums, 0 for guests
) STRICT;

CREATE INDEX artists_main ON artists (sort_key) WHERE main = 1;
CREATE INDEX artists_all ON artists (sort_key) WHERE track_count > 0;

CREATE TABLE albums (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    key             TEXT NOT NULL UNIQUE,
    title           TEXT NOT NULL,
    sort_key        TEXT NOT NULL,
    artist_id       INTEGER REFERENCES artists (id), -- NULL if unknown
    artist          TEXT NOT NULL,
    artist_sort_key TEXT NOT NULL,
    year            INTEGER NOT NULL DEFAULT 0,
    track_count     INTEGER NOT NULL DEFAULT 0,
    duration        REAL NOT NULL DEFAULT 0,
    added_at        INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE INDEX albums_artist ON albums (artist_id, year, sort_key);
CREATE INDEX albums_by_title ON albums (sort_key, artist_sort_key) WHERE track_count > 0;
CREATE INDEX albums_by_artist ON albums (artist_sort_key, year, sort_key) WHERE track_count > 0;
CREATE INDEX albums_by_year ON albums (year, sort_key) WHERE track_count > 0;
CREATE INDEX albums_by_added ON albums (added_at) WHERE track_count > 0;

CREATE TABLE genres (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    key         TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    sort_key    TEXT NOT NULL,
    track_count INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE tracks (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    music_folder_id INTEGER NOT NULL REFERENCES music_folders (id),
    directory_id    INTEGER NOT NULL REFERENCES directories (id),
    path            TEXT NOT NULL,              -- inside the music folder, with slashes
    size            INTEGER NOT NULL,
    mtime_ns        INTEGER NOT NULL,
    content_key     BLOB NOT NULL,              -- recognizes a file that was moved
    missing         INTEGER NOT NULL DEFAULT 0 CHECK (missing IN (0, 1)),
    added_at        INTEGER NOT NULL,

    title           TEXT NOT NULL,
    artist          TEXT NOT NULL,
    album_artist    TEXT NOT NULL,              -- as tagged, empty if not
    album           TEXT NOT NULL,
    genre           TEXT NOT NULL,              -- separated by "; "
    compilation     INTEGER NOT NULL,
    year            INTEGER NOT NULL,
    disc            INTEGER NOT NULL,
    number          INTEGER NOT NULL,
    duration        REAL NOT NULL,              -- seconds
    format          TEXT NOT NULL,
    sample_rate     INTEGER NOT NULL,
    bit_depth       INTEGER NOT NULL,
    channels        INTEGER NOT NULL,
    bitrate         INTEGER NOT NULL,           -- kbit/s
    has_art         INTEGER NOT NULL,
    -- The texts as the file has them, in JSON, if they help to repair garbled ones in the directory. Else empty.
    raw_tags        TEXT NOT NULL,

    artist_id       INTEGER REFERENCES artists (id),
    album_id        INTEGER REFERENCES albums (id),
    -- 0 on an album by the same artist, 1 on another album, 2 without an album
    appearance      INTEGER NOT NULL DEFAULT 2,
    -- Tracks without an album artist are grouped by directory. NULL for the others.
    group_dir       INTEGER REFERENCES directories (id),
    group_key       TEXT,

    sort_key        TEXT NOT NULL,
    artist_sort_key TEXT NOT NULL,
    album_sort_key  TEXT NOT NULL,              -- album, disc, number, file
    file_key        TEXT NOT NULL,
    UNIQUE (music_folder_id, path)
) STRICT;

CREATE INDEX tracks_directory ON tracks (directory_id, missing, file_key);
CREATE INDEX tracks_raw ON tracks (directory_id) WHERE raw_tags <> '';
CREATE INDEX tracks_album ON tracks (album_id, missing, album_sort_key);
CREATE INDEX tracks_artist ON tracks (artist_id, missing, appearance, album_sort_key);
CREATE INDEX tracks_group ON tracks (group_dir, group_key) WHERE group_dir IS NOT NULL;
CREATE INDEX tracks_moved ON tracks (content_key) WHERE missing = 1;
CREATE INDEX tracks_by_title ON tracks (sort_key) WHERE missing = 0;
CREATE INDEX tracks_by_artist ON tracks (artist_sort_key, album_sort_key) WHERE missing = 0;
CREATE INDEX tracks_by_album ON tracks (album_sort_key) WHERE missing = 0;
CREATE INDEX tracks_by_added ON tracks (added_at) WHERE missing = 0;

-- Only tracks that aren't missing.
CREATE TABLE track_genres (
    track_id INTEGER NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    genre_id INTEGER NOT NULL REFERENCES genres (id),
    play_key TEXT NOT NULL, -- album artist, album, disc, number
    PRIMARY KEY (track_id, genre_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX track_genres_order ON track_genres (genre_id, play_key);

CREATE TABLE album_genres (
    album_id INTEGER NOT NULL REFERENCES albums (id) ON DELETE CASCADE,
    genre_id INTEGER NOT NULL REFERENCES genres (id),
    PRIMARY KEY (album_id, genre_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX album_genres_genre ON album_genres (genre_id);

CREATE TABLE favorites (
    track_id INTEGER PRIMARY KEY REFERENCES tracks (id) ON DELETE CASCADE,
    added_at INTEGER NOT NULL
) STRICT;

CREATE INDEX favorites_by_added ON favorites (added_at);

CREATE TABLE plays (
    track_id       INTEGER PRIMARY KEY REFERENCES tracks (id) ON DELETE CASCADE,
    count          INTEGER NOT NULL,
    last_played_at INTEGER NOT NULL
) STRICT;

CREATE INDEX plays_by_time ON plays (last_played_at);
CREATE INDEX plays_by_count ON plays (count, last_played_at);

-- Search. The row IDs are those of the tables. The text comes folded from searchText, and isn't
-- kept a second time (content = ''). Marks are part of words, such as vowels in Hindi and Thai.
CREATE VIRTUAL TABLE tracks_fts USING fts5 (
    title, artist, album, content = '', contentless_delete = 1, prefix = '1 2 3', tokenize = "unicode61 remove_diacritics 0 categories 'L* N* Co M*'"
);
CREATE VIRTUAL TABLE albums_fts USING fts5 (
    title, artist, content = '', contentless_delete = 1, prefix = '1 2 3', tokenize = "unicode61 remove_diacritics 0 categories 'L* N* Co M*'"
);
CREATE VIRTUAL TABLE artists_fts USING fts5 (
    name, content = '', contentless_delete = 1, prefix = '1 2 3', tokenize = "unicode61 remove_diacritics 0 categories 'L* N* Co M*'"
);
