# Changelog

All notable changes to this project are documented in this file. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project follows
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- Server foundation: configuration, SQLite storage, versioned API with live updates, optional
  admin password, and API tokens.
- `YAMUSI_ALLOWED_HOSTS` and `YAMUSI_TRUSTED_PROXIES`, for host names and reverse proxies.
- MusicCast client: discovery, control, events, and linking.
- `yamusi check` tests real receivers. `yamusi simulate` runs simulated ones.
- Music library: scans, live updates from local folders, browsing, search, favorites, and album
  art, in the API under `/api/v1/library`.
- Signed media addresses for receivers, with FFmpeg conversion of what they can't play.
- `scripts/demo-music` creates made-up music for trying yamusi.
- Web app frame with dark and light themes, for phones, tablets, and desktops.
