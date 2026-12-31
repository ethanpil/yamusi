-- Files in the music folders that the last scan couldn't read. They can be songs that the library
-- knows, if they were damaged later.

CREATE TABLE unreadable_songs (
    music_folder_id INTEGER NOT NULL REFERENCES music_folders (id) ON DELETE CASCADE,
    path            TEXT NOT NULL,    -- inside the music folder, with slashes
    sort_key        TEXT NOT NULL,    -- by directory, then by name
    reason          TEXT NOT NULL,    -- a word that only the program knows
    tried_at        INTEGER NOT NULL,
    PRIMARY KEY (music_folder_id, path)
) STRICT, WITHOUT ROWID;

CREATE INDEX unreadable_songs_order ON unreadable_songs (music_folder_id, sort_key);
