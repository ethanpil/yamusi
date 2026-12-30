-- Stations that people saved, and those from Radio Browser that played without being saved.

CREATE TABLE stations (
    id               TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    url              TEXT NOT NULL UNIQUE,
    favicon          TEXT NOT NULL DEFAULT '', -- where the picture came from, empty for none
    radio_browser_id TEXT NOT NULL DEFAULT '', -- empty if people entered the address
    position         INTEGER NOT NULL,
    created_at       INTEGER NOT NULL
) STRICT;

CREATE UNIQUE INDEX stations_radio_browser ON stations (radio_browser_id) WHERE radio_browser_id <> '';

-- What plays can go on after a restart without asking Radio Browser. Only the latest ones are kept.
CREATE TABLE heard_stations (
    radio_browser_id TEXT PRIMARY KEY,
    name             TEXT NOT NULL,
    url              TEXT NOT NULL,
    favicon          TEXT NOT NULL,
    heard_at         INTEGER NOT NULL, -- when it played last
    confirmed_at     INTEGER NOT NULL  -- when Radio Browser last said all this
) STRICT;
