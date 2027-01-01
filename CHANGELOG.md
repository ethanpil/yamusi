# Changelog

All notable changes to this project are documented in this file. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.0.5] - 2027-01-01

### Added

- Color schemes under **Settings**: purple, blue, teal, green, yellow, orange, and gray, beside magenta (0944a3d).

### Changed

- "Turn everything off" stands out, has a power icon, and asks first (dd1bd0f).

### Fixed

- The page didn't reload after an update if someone had just chosen something in the settings (96a312a).

## [0.0.4] - 2027-01-01

### Added

- HTTPS without any settings, on the same port as HTTP, with a certificate that yamusi makes itself (f06b352).

### Changed

- `YAMUSI_HTTPS_ADDR` is optional, and only adds another port for HTTPS (f06b352).

## [0.0.3] - 2027-01-01

### Changed

- The queue button in the player bar is bigger, has an outline, and shows its name if there is room (8c68e50).

### Fixed

- The selected zones were forgotten after 10 minutes without use although music played there, and after a reload (f5ac3b3).

## [0.0.2] - 2026-12-31

### Added

- Menu on albums, artists, and playlists, and for all songs: shuffle, play next, add to queue, or add to playlist (f7563b2).
- Album, time, place in the queue, and format in the player bar (f7563b2).
- Template for Unraid (40e258d).
- Heart in the player bar (2bc2939).
- Installable app, with a page for when yamusi can't be reached (da7f4c1).
- List of songs that can't be read, with reasons and "Try again" (6af8725).
- Search finds genres and folders (cf24875).
- Question before songs are added to a playlist that already has them (cf24875).
- Undo for changes of the queue, and the time left in it (57149db).
- Move music to other zones with its queue and position (d5058e4).
- Sleep timers can let the song finish, or end after it (a335965).

### Changed

- The menu of albums, artists, and playlists is on the cover, and its dots are upright (2bc2939).
- API: moving, removing, and clearing in the queue answer 200 with an outcome instead of 204 (57149db).

### Fixed

- The menu for more pages was cut off on narrow phones (2bc2939).

## [0.0.1] - 2026-12-31

### Added

- Server foundation: configuration, SQLite storage, versioned API with live updates, optional
  admin password, and API tokens.
- `YAMUSI_ALLOWED_HOSTS` and `YAMUSI_TRUSTED_PROXIES`, for host names and reverse proxies.
- MusicCast client: discovery, control, events, and linking.
- Receiver test in the settings, under `/receiver-test` in the API, or with `yamusi check` while yamusi is off. `yamusi simulate` runs simulated receivers.
- Music library: scans, live updates from local folders, browsing, search, favorites, and album
  art, in the API under `/api/v1/library`.
- Signed media addresses for receivers, with FFmpeg conversion of what they can't play.
- `scripts/demo-music` creates made-up music for trying yamusi.
- Receivers are found, followed, and controlled: power, volume, inputs, sleep timers, and links that
  never change other zones without asking.
- Player: queues, gapless playback, resume after a restart or when someone else used the receiver, and
  undo.
- API for receivers, zones, and groups of zones, under `/receivers`, `/zones`, and `/groups`.
- API for playback: play, transport buttons, queues, resume, and undo.
- Radio: saved stations, Radio Browser search, pictures, and live titles, under `/stations`.
- Playlists, automatic ones, and M3U import and export, under `/playlists`.
- Search under `/search`: the library, playlists, saved stations, inputs of all receivers, scenes, schedules, and
  announcements, with the number of matches.
- Sound settings of zones, under `/zones/{id}/sound`.
- Tuner and receiver presets, under `/receivers/{id}/tuner` and `/receivers/{id}/presets`.
- Shuffle and repeat for what receivers play by themselves.
- Web app frame with dark and light themes, for phones, tablets, and desktops.
- Web app: zone list with groups, player, inputs, sleep timer, and undo.
- Web app: queue with drag to reorder, and settings for receivers, zones, groups, music folders, password,
  and API tokens.
- Web app: a button in the player bar opens the queue, on every page and without a selected zone.
- Web app: start page, library with letters to jump to, folders, and favorites.
- Web app: one search field above every page. It starts with what the page shows, and also says what was found elsewhere.
- Web app: playlists that people make, order, import, and export, and "Add to playlist" in every menu.
- Web app: radio with saved stations, search, and adding by address, a page for the tuner, receiver presets
  among the inputs, and sound settings for each zone.
- Web app: announcements by microphone or from a file, an Announce button that works while people hold it, and backup
  and restore in the settings.
- Web app: scenes on the start page, "Save as scene" for what zones do now, and schedules that play music, scenes,
  or announcements once or every week.
- API: `GET /library/letters`, `folderId` of songs, and the playlists `favorites` and `songs` for `/play`.
- `make e2e` tries the web app in a real browser, with simulated receivers and a local radio station.
- Receivers of the same model get numbers, such as "RX-S602 2".
- Names in every script: files and tags in old encodings, separate accents, and searches without vowel points
  or accents. The app keeps the order of lines with Hebrew or Arabic names.
- Searches in Hebrew and Arabic also find words with a prefix, such as "the" or "in".
- Downloads for Linux, macOS, and Windows, and a Docker image for amd64, arm64, and armv7.
- README with installation, usage, and all options.
- `THIRD_PARTY_NOTICES.txt` lists the licenses of all included software. `make notices` creates it.
- Scenes that set volumes, turn off zones, and start something, under `/scenes`. `/scenes/capture` describes what zones do now.
- Backup and restore, also on another computer, under `/backup`.
- `yamusi reset-password` removes a forgotten admin password.
- Schedules, once or weekly, for music, inputs, scenes, and announcements, with volume, fade-in, and end,
  under `/schedules`.
- Announcements from recordings or audio files, saved or played once, under `/announcements`. The music goes on afterward,
  also if yamusi restarts in the middle.
