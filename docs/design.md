# Yamusi design

This page records what yamusi is, how it behaves, and why. The owner approved it on
2026-12-30. For how the code is organized, see [architecture.md](architecture.md). For
receiver behavior, see [musiccast-notes.md](musiccast-notes.md).

## Purpose

Yamusi is a self-hosted MusicCast server and controller that replaces Yamaha's app for
everyday use. It serves one household on a local network. It does two jobs:

- **Player:** it owns the queue, playlists, library, radio, and schedules, and keeps playing
  with no browser open.
- **Remote:** it controls what receivers play by themselves, such as HDMI, Bluetooth, tuner,
  and Spotify Connect.

Speed and reliability come before the number of features. The UI always shows the real
receiver state, recovers by itself after a dropout, and explains failures.

## Zones and control

**The zones you select are the zones you control.** Playing music in several selected zones
links them. There is no separate linking step.

- One fixed list that never rearranges: **Everywhere**, saved groups, then each receiver with
  its zones indented below it.
- Tapping a name selects only that entry. **+** adds a zone to the selection. Tapping the
  only selected entry clears it.
- Tapping **Everywhere** first asks "Play to every zone on all devices?"
- Groups, receivers, and Everywhere have one icon each. Zones have none. Whole rows are
  tappable. Icons come from a built-in set of 24. One highlight color means "selected".
  People choose it as part of a color scheme, for their browser only. Magenta is the usual one.
- Nothing is selected when the app opens. The selection clears after 10 minutes without use. Music that
  plays in a selected zone counts as use. It belongs to one browser tab, where it lasts through a reload,
  and is never sent to the server as shared state.
- With nothing selected, choosing music asks where to play it. After "Yes, everywhere", it plays at once.
- **Zones that aren't selected never change without asking.** The server enforces this for
  every client. See "Conflicts" below.
- **Undo** is offered for 30 seconds after starting, moving, or stopping music, and after changes of the queue. Zones that
  someone changed since then stay as they are. An undo of a queue change never interrupts the song that plays, and yamusi
  refuses it if someone changed the queue since.
- **Move** lets the music of the selected zones go on in others, with its queue, position, shuffle, and repeat, playing or
  paused as before. Selected zones that aren't chosen stop. If no new zone works, the music stays where it was.
- Each zone shows what it plays and with whom. Selected zones show a volume slider. The
  player bar has a volume for the whole selection that keeps the balance between zones.
- Each zone has a maximum volume that nothing in yamusi can exceed.
- Unsupported inputs and functions are disabled or hidden, from the receiver's own report.

### Conflicts

| Situation | What yamusi asks |
|---|---|
| Playing network music in a zone whose receiver already plays network music in unselected zones | Play there too, or stop those zones |
| Playing network music in a zone that can only follow Main (RX-S602 Zone 2) without Main | Add Main, or leave the zone out |
| Moving music that unselected zones hear, too | Stop there, or keep playing there |
| Stopping a zone that another zone follows | Stop both |
| Turning on a zone when silent zones that follow it would start to sound | Turn it on anyway |
| Resuming a zone whose partners are paused on the same music | Resume together |
| Pausing, skipping, or seeking when unselected zones hear the same music | Do it for all of them |
| Changing the queue, shuffle, or repeat when unselected zones hear the same music | Change it for all of them |
| Tuning the radio when unselected zones hear the same tuner | Tune it for all of them |
| Playing an input that some selected zones can't reach | Play in the rest |

### Outside changes

If someone uses the remote, HDMI, or another app while yamusi plays, yamusi gives way. It
keeps the queue and place and offers **Resume**. It takes a receiver back by itself only for
a schedule or an announcement.

### Power

Playing to a sleeping zone wakes it. Stopping leaves it on, except when other zones of the
same receiver keep playing the same music. They share one network player, so the zone is turned
off. A zone that yamusi woke is also turned off if it would go back to another input, such as the TV, or if it
couldn't join the music.
Each zone has a power button, and one button turns everything off after a question. Schedules and
announcements turn off only the zones they turned on.

## Library

- Several read-only music folders, on local disk or a mounted share. Designed for 200,000
  tracks. Yamusi never writes to them.
- Browse by artist, album, song, genre, and folder (the real directory layout). Search covers
  all of these, playlists, saved stations, inputs, scenes, schedules, and announcements. The field above every
  page starts with what the page shows, and people can widen it.
- Local changes are noticed right away. A full check runs hourly, daily (default, overnight),
  weekly, monthly, or only by hand, plus **Scan now**. A check compares file sizes and dates
  and opens only new or changed files.
- Album art comes from the file, then the folder. Online lookup (MusicBrainz and Cover Art
  Archive) is off until enabled. Results are cached in the data folder.
- Songs that can't be read are listed in the settings, with the reason and a way to try them again.

## Playback

- One queue per stream. Playing a song queues the rest of its album or playlist, as Spotify
  does. **Play** replaces the queue. **Play next** and **Add to queue** keep it, and work for everything with songs:
  albums, artists, genres, folders, playlists, and the whole library. Also drag to reorder, shuffle, repeat, and save as playlist.
- One answer to the question about queue changes is good for more changes, until other zones hear the queue.
- Original files are sent untouched. FFmpeg converts only what a receiver can't play.
- The Queue page shows the time left, except while something repeats.
- The queue and position survive a restart.
- Radio always goes through yamusi, which handles HTTPS, playlists files, and odd codecs.

## Playlists, radio, and receiver sources

- Yamusi keeps its own playlists, plus automatic **Favorites**, **Recently added**, **Recently
  played**, and **Most played**. M3U import and export.
  - Songs whose files are gone stay in playlists, marked as missing. That includes the songs of a
    removed music folder, which come back if the folder is added again.
  - Adding songs that a playlist already has asks first: add only the new ones, or all of them. New playlists never ask.
- Radio Browser search (can be turned off) and stations by URL.
- Tuner, inputs, and Yamaha's presets, in the same interface as everything else.
- A sound page per zone shows only what that zone supports. Changing Wi-Fi or IP settings is
  deliberately left out, because a mistake cuts the receiver off.
- Sleep timer, up to 12 hours. It ends when the zone is turned off. It can let the song finish, for up to 30 more minutes, or
  end after the current song. Other zones that hear the same music go on. A song that stays paused for 5 minutes doesn't keep
  zones on.

## Automation

- **Schedules** run once or weekly and start a song, album, folder, playlist, station, input,
  scene, or saved announcement on chosen zones, with a volume, an optional fade-in, and an
  optional end time. A schedule replaces what is playing. A start missed by more than five
  minutes is skipped and reported. During an announcement, the start waits for its end. What people choose
  meanwhile stays.
  - At its end, a schedule turns off the zones that it woke. In the others, it only stops the music. HDMI and
    the like go on there, because only turning off the zone would silence them.
- Yamusi refuses to save schedules that overlap on the same zones, or on zones that share one
  network player. Radio, inputs, and repeating playlists need an end time. Other items use
  their own length. Announcements are exempt.
- A schedule or scene with an input, tuner station, or preset needs a zone of the receiver that has it. Otherwise, that
  receiver would have to change without being chosen, so yamusi refuses to save it.
- **Scenes** set zones and volumes, and optionally start something. A scene without content
  leaves the music alone, and turns no zone on. One undo takes back a whole scene.
- **Announcements** are recorded in the browser or uploaded, can be saved and reused, and play
  at each zone's announcement volume. Do-not-disturb zones are skipped. Yamusi interrupts the
  music, plays the clip, then restores source, volume, links, and position.
- **Backup** exports and restores settings, playlists, favorites, plays, groups, stations, schedules, scenes,
  announcements, and the names and settings of receivers and zones. It never has the password, logins, or API tokens. A restore
  replaces all of that or nothing, keeps a copy of how it was, and finds songs again on another computer.

## Access

One household, no per-person accounts. An optional admin password and API tokens for other
apps. `yamusi reset-password` helps those who forgot it. HTTPS is optional, but browsers need
it to record clips. It works on the same port as HTTP, with a certificate that yamusi makes itself. People can use their own.

## Limits we accept

- One network stream per receiver. The RX-A6A's zones share it. RX-S602 Zone 2 hears network
  music only by following Main (party mode).
- Announcements interrupt music. Spotify and AirPlay may not resume.
- Yamaha's app is still needed to register devices, sign in to services, and pair wireless
  speakers.
- HDMI-only zones (RX-A6A Zone 4) are left out of music, groups, and Everywhere. They appear
  for power and input only.

## Later

Raspberry Pi and USB sound card players, Spotify and Deezer, Navidrome, smart playlists, Home
Assistant, volume leveling, and possibly speech. Piper was rejected for its GPL license.
Kokoro-82M in a separate container is the likely engine.
