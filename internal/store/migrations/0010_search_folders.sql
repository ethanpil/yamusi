-- Search finds genres and folders, too. search_text and sort_key are the functions in library_text.go, so
-- that libraries from before don't need a new scan.

ALTER TABLE directories ADD COLUMN sort_key TEXT NOT NULL DEFAULT ''; -- of the name, as in the other tables

UPDATE directories SET sort_key = sort_key(name);

CREATE INDEX directories_by_name ON directories (sort_key) WHERE track_count > 0;
CREATE INDEX genres_by_name ON genres (sort_key) WHERE track_count > 0;

-- As in 0002_library.sql.
CREATE VIRTUAL TABLE genres_fts USING fts5 (
    name, content = '', contentless_delete = 1, prefix = '1 2 3', tokenize = "unicode61 remove_diacritics 0 categories 'L* N* Co M*'"
);
CREATE VIRTUAL TABLE directories_fts USING fts5 (
    name, content = '', contentless_delete = 1, prefix = '1 2 3', tokenize = "unicode61 remove_diacritics 0 categories 'L* N* Co M*'"
);

INSERT INTO genres_fts (rowid, name) SELECT id, search_text(name) FROM genres;
INSERT INTO directories_fts (rowid, name) SELECT id, search_text(name) FROM directories;
