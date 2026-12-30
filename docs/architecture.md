# Architecture

One Go binary holds the server, the API, and the built web app. FFmpeg is an external program.

```
web (Svelte) ── HTTP/JSON + SSE ──► internal/api ──► internal/player ──► internal/house ──► internal/musiccast ──► receivers
                                        │                 │                                       ▲
                                        ├─► library, playlist, radio, schedule, scene, announce   │ plain HTTP
                                        └─► internal/store (SQLite)     internal/media ───────────┘ /media/...
```

## Packages

| Package | Job |
|---|---|
| `cmd/yamusi` | Commands: `serve` (default), `check`, `simulate`, `healthcheck`, `version` |
| `internal/config` | Flags and `YAMUSI_*` environment variables |
| `internal/model` | Types shared by packages and the API. No logic beyond small helpers |
| `internal/store` | SQLite, migrations, and every SQL statement. One file per feature |
| `internal/musiccast` | Protocol only: `yxc` client, `upnp` (SSDP, AVTransport), `events` (UDP), `sim` (fake receivers) |
| `internal/house` | Known receivers and zones, polling, live state, volume, power, inputs, links, and the conflict rules |
| `internal/media` | Signed media URLs, file serving with ranges, FFmpeg conversion, radio proxy |
| `internal/library` | Scan, watch, tags, art |
| `internal/player` | Streams, queues, advancing, resume, giving way to outside changes |
| `internal/playlist`, `radio`, `schedule`, `scene`, `announce`, `backup` | One feature each |
| `internal/api` | Huma v2 routes, auth, SSE. Thin: it validates and calls the packages above |
| `internal/command` | Starts external programs without yamusi's environment variables. Nothing else may start any |
| `internal/web` | Embeds `web/dist` |
| `web` | Svelte 5 + Vite + TypeScript single-page app |

Dependencies point downward only. `house` never imports `player`. Features never import `api`.

## Rules

- **The server enforces the "never change unselected zones" rule.** A request that would do so
  returns HTTP 409 with a `model.Conflict` that lists the choices. The client repeats the
  request with `resolve` set to the chosen option's `id`. No client may work around it.
  Automation passes `house.ResolveAuto`, which takes what the job needs.
- Every receiver call takes a `context` and has a timeout. Calls to one receiver are serialized
  through its device goroutine or lock; receivers misbehave under parallel requests.
- Polling alone must be enough. UDP events only make it faster.
- Never hold a lock while doing network, disk, or database work that can block.
- IDs in the API are strings. Zone IDs are `<receiverID>.<zone>`, such as `00a0de0000a6.zone2`.
  A receiver ID is its lowercase `device_id`.
- Volumes in the API are 0–100 percent of the receiver's raw range. `house` converts and applies
  the zone's maximum. Nothing else sets volume.
- Times in the API are RFC 3339. Durations are seconds as numbers.
- `time.Now` goes through a clock field where logic depends on it (schedules, sleep, resume), so
  tests don't wait.
- No CGO. The binary must build with `CGO_ENABLED=0`.
- Never log or return passwords, tokens, or media signatures.
- Real identifiers from anyone's receivers never enter the repository.

## State and live updates

`GET /api/v1/state` returns `model.State`. `GET /api/v1/events` is an SSE stream: event `state`
with a full `model.State` on every change (coalesced to at most 5 per second), plus `library`
for scan progress and `changed` with `{topic}` when a list such as `playlists` should be fetched
again. A full snapshot keeps clients simple: no merging, no missed deltas.

## Pictures

`GET /api/v1/art/{kind}/{id}` serves pictures to the web app. Each `artUrl` ends in `?v=` and a
number that changes when pictures do, so a page that is open shows a new cover. Clients add
`&size=`. An `artUrl` doesn't promise a picture: 404 means there is none.
`artwork.Service.LinkTracks` and its siblings fill in the addresses.

## Media URLs

Receivers fetch `http://<media base>/media/<signature>/<kind>/<id>...` over plain HTTP. The
signature is an HMAC, so the media path needs no login. The base address is `YAMUSI_MEDIA_URL`, or
the local address that routes to that receiver.

## Testing

`internal/musiccast/sim` runs fake receivers from captured capability reports. They speak YXC,
AVTransport, and UDP events, enforce the one-player rule, fetch the media they are told to play,
and advance time. `yamusi simulate` runs them for hand testing; tests start them in-process.

`scripts/demo-music DIRECTORY` creates 40 made-up albums in many formats, for hand testing and
screenshots. It takes about a minute.
