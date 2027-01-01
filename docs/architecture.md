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
| `cmd/yamusi` | Commands: `serve` (default), `check`, `simulate`, `reset-password`, `healthcheck`, `version` |
| `internal/config` | Flags and `YAMUSI_*` environment variables |
| `internal/model` | Types shared by packages and the API. No logic beyond small helpers |
| `internal/charset` | Text in old encodings, and cutting names between characters |
| `internal/store` | SQLite, migrations, and every SQL statement. One file per feature |
| `internal/musiccast` | Protocol only: `yxc` client, `upnp` (SSDP, AVTransport), `events` (UDP), `sim` (fake receivers) |
| `internal/house` | Known receivers and zones, polling, live state, volume, power, inputs, links, and the conflict rules |
| `internal/media` | Signed media URLs, file serving with ranges, FFmpeg conversion, radio proxy |
| `internal/library` | Scan, watch, tags, art |
| `internal/player` | Streams, queues, advancing, resume, giving way to outside changes |
| `internal/playlist`, `radio`, `schedule`, `scene`, `announce`, `backup` | One feature each |
| `internal/musiccast/check` | Tests of real receivers, for `yamusi check` and `receivertest` |
| `internal/receivertest` | Runs these tests inside the server, while everything else pauses |
| `internal/api` | Huma v2 routes, auth, SSE. Thin: it validates and calls the packages above |
| `internal/command` | Starts external programs without yamusi's environment variables. Nothing else may start any |
| `internal/web` | Embeds `web/dist` |
| `internal/tools/notices` | Build tool, not part of yamusi: writes `THIRD_PARTY_NOTICES.txt` |
| `web` | Svelte 5 + Vite + TypeScript single-page app |

Dependencies point downward only. `house` never imports `player`. Features never import `api`.

## Names in many scripts

- **Paths stay as they are on the disk**, byte for byte, in the database and for FFmpeg. Names can be invalid UTF-8,
  or write "è" as one character or as two.
- **Clients get paths from `library.PathText`** and send them back to `library.PathOf`, because JSON can't hold bytes that
  aren't UTF-8. People see `store.ReadablePath`. Two different names can look the same to people.
- **People see `store.ReadableName`**: one line, decoded from an old encoding if necessary, with accents in one piece.
- **`fold` in `internal/store/library_text.go` decides what is the same** for albums, artists, search, and sorting. It drops
  case, accents, and Hebrew and Arabic vowel points, and treats final Hebrew letters as usual ones. Go code outside the
  store compares with `store.SameText`.
- **Scripts without spaces** (Chinese, Japanese, Korean, Thai, and more) are indexed as single characters and searched as phrases.
- **Hebrew and Arabic prefixes**, such as "the" and "in", are part of the next word. `withoutPrefix` finds them, and the
  index has the rest of the word, too, behind a sign. So the exact word always comes first.
- **`GET /search` finds everything that has a name.** Songs, albums, artists, genres, and folders have an index. For short lists, such as
  playlists, inputs, and scenes, `store.Named` compares each name by the same rules, and a test compares both. To add a kind,
  give `api.SearchServices` a function for it. Nothing in there may contact the internet.
- **Migrations can call `sort_key()` and `search_text()`**, which `store/migrate.go` registers with SQLite. So a new index over
  names needs no new scan. Whatever writes the name of a genre or directory must also write its row in `genres_fts` or
  `directories_fts`. `checkLibrary` in the tests compares them.
- **Counts of a search end at 1000** (`model.Count`), because counting all matches takes longer than finding the best.
- **Damaged tags** (Hebrew or Russian marked as Latin-1) are repaired by `charset.Repair`, only if no Western
  reading makes sense. It judges all songs of a directory that share a word, such as a short artist. So `store/library_tags.go`
  does it when songs are saved, and keeps the file's own texts in `raw_tags` for the next scan.
- **A path can change between one-piece and separate accents**, part by part. Songs are recognized by their content, and
  directories by `respelledDirectory`, which also moves their subdirectories. `followSpelling` does it for music folders.
- **In the app**, a name alone in an element gets `dir="auto"`, and joined facts go into `Line`. Sentences
  and joined names never get it, or they run backward when a Hebrew name comes first. If a text can be either, use
  `direction` (`lib/bidi.ts`). In a sentence, wrap the name in `isolated` (`lib/bidi.ts`), or in `model.Isolated` on the server. In one line that can be cut off,
  the name needs an element of its own even within a sentence, or Hebrew loses its start. Names stay at the left, like
  all others in a list.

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

## How the house changes something

1. An action claims the receivers that it needs, and looks at them again.
1. The planner tries every zone as the leader on a copy of the house, and takes the way that changes
   the least. If a zone that nobody selected would hear something else, the action ends here with a
   `model.Conflict`.
1. The steps run, at the same time for different receivers. A zone that fails is left out, and
   the rest goes on. If yamusi woke it, it is turned off again, because its old input could make a sound.
   If somebody chooses something else with the remote in a zone that nobody selected, that zone isn't part of this anymore.
   The same goes for zones that follow it, for all attempts, and for zones that go back after an undo or an announcement.
1. The house looks at what came of it (`conclude`). If other music that had to move didn't arrive, because somebody took its new
   leader or a link failed, it goes on from another receiver or tries once more. Where it can't go on, zones go back to what they
   did before the link. Selected zones that didn't join get a second attempt of the whole action.
1. The house returns a `house.Route`. `player` starts the music there.

A newer action for the same zones ends an older one, but only between steps, so no group stays half
linked. `house` knows which receivers play yamusi's music (`Own`), because only that music can go on
from another receiver.

Only `player` calls `Connect`, `Release`, and `Restore`, because it looks after the queues that a `house.Result`
moves or ends. Everything else that changes what zones hear calls `player`: `Play`, also for inputs, `Join`,
`Stop`, and `AllOff`.

## How the player plays

A stream is one queue, or one endless thing such as a station, in the zones that hear it together.

- **One goroutine per stream sends the music.** Commands such as "next" change only what the stream
  should do, and return at once. The goroutine catches up, and drops what a newer command made pointless.
- **Actions change zones.** `player` lets actions that touch the same streams wait for each other. The
  streams rest meanwhile, and then follow the `house.Result`.
- **It compares, and never assumes.** Each start gets an address with a new tag. `judge` recognizes by it
  whether the receiver plays the current song, went on to the next one, or plays something foreign.
- **It gives way.** If someone else takes a receiver, the stream becomes a `model.Resumable`. If only
  some zones leave, the others keep the music, from another receiver if necessary.
- **Gapless changes are a bonus.** The receiver gets the next song about a minute before the end. If it
  forgets it, the player starts the song itself.
- **Everything is saved.** After a restart, a stream goes on if its receiver still plays its address.
  Otherwise, people can resume it. At shutdown, the player ends before `media` and `house`, so that it doesn't
  mistake their end for a problem with the music. It first waits for canceled actions, which turn off zones that they woke.
- **The queue has its own table.** SQLite rewrites whole rows, and the position is saved every 10 seconds.
  A row with both would cost megabytes each time for a long queue.
- **An undo of a queue change** (`queueundo.go`) puts the old entries back around the current one. It works only while the queue
  still has the version that the change left. Undoing one makes the one before it valid again. The entries that all these
  undos hold together are limited.
- **The time left** comes from song lengths in the queue's entries. `measure` looks them up in the background, without `mu`, and
  `queue.later` adds them up only when the songs or the current one changed.
- **`Transfer` moves a stream** with one plan of `house.Connect` (`Leaves` and `From`). The plan connects the new zones first. Its
  steps marked `last` silence the old ones, and don't run if no new zone works. An undo calls `goHome` first.
- **Sleep timers can wait for a song.** The house keeps the timers (`house/sleep.go`), and the player says when songs end
  (`Player.SongEnds`). If zones go off after the current song, the receiver gets no next one, or has to forget it. The next
  song waits until these zones are off (`stream.nodding`), and then goes on for the others after a short gap.
- **Random households test it.** `TestChaos` and its neighbors compare what yamusi shows with what
  simulated zones hear. To look for rare problems, set `YAMUSI_TEST_SEEDS=10`.

What receivers bring themselves is in `internal/player/receiver.go`. Items of the kinds `tuner` and `preset`
carry the receiver in their ID, such as `<receiver ID>:fm:88500` and `<receiver ID>:3`. They set `Program.Then`,
which tells the planner that zones on the same input would notice the change. `house.Saved` also remembers the
station of a tuner, so undo and announcements bring it back. Receivers don't say which preset they play, so that
can't come back.

Some inputs can't be sent to other receivers. `player.CheckZones` knows, and schedules and scenes ask it only when their item or
zones change. So those that were saved before can still be renamed or turned off. The web app's form is
stricter: it asks for other zones first.

To add something new to play, give `player.Options.Resolvers` a `player.Resolver` for its kind.

## Sound settings

`soundControls` in `internal/house/sound.go` lists the settings that yamusi knows. A zone has those in its
capability report and status. The API describes them as switches, sliders, and choices, so clients show them without
knowing models. To add a setting, add a line there. `soundVersion` of a zone tells clients when to fetch them again.

## How playlists work

- **An entry is a song at a place.** The same song can be in a playlist twice, so changes name entries.
  Positions have wide gaps, so a move writes one row, even with 50,000 songs.
- **The server decides which songs are repeats**, because an album is sent as one item. `repeats: ask` answers with a conflict of
  kind `repeated`, whose options are values for `repeats`. It checks and adds in one transaction. Each song counts once, and
  missing songs count as being in the playlist. Without the field, everything is added.
- **Automatic playlists are queries** with fixed IDs, in `store/playlists.go`. Only the library's own
  changes are announced for them: `favorites` and `library`.
- **Songs never disappear from playlists by themselves.** Removing a music folder is the only thing that
  deletes tracks. Then `lost_tracks` keeps what is needed to show, export, and recognize them.
- **M3U files come from other computers.** `playlist/match.go` compares paths from the end, and guesses
  only if the title or length supports it. If both contradict, only the song's whole path counts, so that exports
  work after tags change. It reports the rest.

## How schedules run

`internal/schedule` has the details in its package comment.

- **Overlaps are compared on the wall clock.** `instant` turns those times into real ones without ever changing their
  order. So what doesn't overlap there never does, not even when daylight saving time begins or ends.
- **A loop looks at the clock** every 2 to 10 seconds. Timers alone stand still while a computer sleeps, and know
  nothing of a clock that is set.
- **A start is noted before it happens** (`handled_at`), so it never happens twice. Starts that are more than
  5 minutes late become a notice.
- **A run remembers what is the schedule's own:** the stream, its zones, and which of them it woke. It drops zones that
  people turn off or use for something else. It is saved, so the end also comes after a restart.
- **A start is saved before it changes anything** (`attempt`), with how the zones were. If yamusi dies in the first seconds, the
  next start of the program begins again, and still turns off in the end what the first attempt woke.
- **A start waits until announcements in its zones are over** (`player.Reserve`), and at most as long as they may
  take. It simply stays due, so each look at the clock decides again with what is true by then: the plan, the scene, its zones,
  and other announcements. That time doesn't count as late (`Service.held`), and the end stays as planned. All of its zones
  wait, so they start together. Music and scenes that are planned for later on the same receivers wait behind it. New
  announcements wait until the music plays, and then interrupt it.
- **What people choose after the planned start stays**, in yamusi or with a remote during yamusi's music. The schedule leaves
  out these zones, and others on their receivers that would take the music from them, also if those only send an input to them
  (`Service.untouched`). It waits while yamusi still looks for the songs that people chose (`Player.arrive`). `player` knows who
  asked, because only automation uses `house.ResolveAuto`. After a restart, it doesn't know this anymore.
- **`Player.choose` is the only place that notes such a choice.** `settle` calls it for all actions, and `together` for commands to
  what plays already, such as pausing or adding songs. So a new feature that uses `begin` or `together` counts by itself. Zones
  that an answer adds or stops count, and those that it leaves out don't. An undo isn't a choice: in zones that go
  back, only what people had chosen before the undone action counts. `TestRoutesThatChoose` lists what counts by route.
- **The next schedule takes over zones** before the last one ends, so they stay on in between. Whether the zone was
  woken moves along.

## How announcements work

`internal/announce` keeps the recordings, and `player.Interrupt` plays them. An upload becomes FLAC, as loud as all others,
in `announcements` in the data directory. The media server makes the MP3 for receivers from that before the music stops.

- **What it interrupts is saved before the first change**, in the table `interruptions`. After a crash, yamusi puts the zones
  back if the announcement was over less than 10 minutes ago. Later, it only restores volumes, and the music can be resumed.
- **Zones that someone changed meanwhile stay that way.** Volumes are separate: a zone that someone switched to HDMI
  still loses the volume of the announcement, unless someone changed that, too.
- **Receivers are read again right before zones go back** (`house.LookAgain`), because events come late or get lost. Otherwise,
  what somebody just did with the remote would be undone.
- **What was silent stays silent.** Such a zone stays on, or is turned on again, only if it hears nothing then.
- **Party mode comes back**, too, if the announcement had to end it, and ends if only the announcement needed it. If people
  turn it on or off meanwhile, it stays like that. Receivers refuse it while Main is off. Then zones
  whose own inputs would sound stay off.
- **A restart recognizes the announcement by its address**, which is saved before the receiver gets it. Zones that were
  still waking up when yamusi died are turned off once they are on.
- **A zone that is off takes no volume.** So if someone turns a zone off during an announcement, yamusi waits until it is on again.
- **Pausing or stopping an announcement asks for silence.** Zones go back, but the music waits.
- **One announcement plays at a time.** The others wait, and their questions come at once, while someone is there to answer.
- **No answer adds a zone with do not disturb** (`house.ConnectRequest.Avoid`), not even `ResolveAuto`.

## How scenes run

- **A scene is one action.** `player.Play` takes the zones to turn off and the volumes along (`PlayRequest.Off` and `Volumes`), so
  every question comes before any change, and one undo takes back everything.
- **Without content**, `player.Arrange` sets volumes only in zones that are on, and doesn't touch their music.
- **Undo restores a volume only if nobody changed it since.**

## How backups work

A backup is a ZIP file with JSON, described in `internal/backup/archive.go`. It isn't a copy of the database, because it must fit
other installations and later versions.

- **Each feature has a `backup.Part`** for its own data. `newBackup` in `cmd/yamusi` lists them. To add one, read `backup/part.go`.
- **Songs are described, not numbered.** A restore looks for the same file by size and tags, then for the same song at a similar
  path, and then waits: `lost_tracks`, `lost_favorites`, and `lost_plays` keep the rest until a scan finds it.
- **The number of values in a backup is limited**, not only its size. A ZIP file of 60 KB can hold a list that needs gigabytes.
- **All parts change in one transaction**, after everything was read and checked. Before that, a copy goes to `backups` in
  the data directory. The latest five stay.
- **Receivers and music folders are only added**, never removed. Receivers come with their IP address, so that they are found
  without a search.
- **The version goes up** only if an older yamusi would read the file wrongly. Unknown parts give a warning.

## Testing receivers

`receivertest` runs the tests of `musiccast/check` while yamusi runs. The receivers belong to the test alone until it ends.

- **Everything pauses in one order, and goes on in the opposite one:** `schedule.Pause`, `player.Suspend`, `house.Lend`,
  `media.LendTest`. If a step fails, the earlier ones are undone. So nobody sees the states that the test made.
- **`house.Lend` is the gate.** It waits for what has begun. Then, each request to a receiver fails with `ErrTesting`, which is
  status 423 in the API, and the state stays as it was. `Return` reads all receivers before the gate opens.
- **Queues become `model.Resumable`.** Nothing starts again by itself, except links to inputs such as TV.
- **Only the player knows which links still have to come back** (`Player.returning`). It tells `receivertest` each change, for the
  database. If another test begins first, that one brings them back. If people choose something else, nobody does.
- **Before the test changes a receiver, `receivertest.before` in the settings has its state**, and the links that come back. If the
  program is killed, the next start restores both, for an hour at most. `New` pauses schedules and music for that, before
  they run. It waits only 5 seconds for the receivers.
- **A receiver that is away then, or drops out during a test, is late.** `receivertest` restores it alone when it answers
  (`house.Borrow`), and nothing else pauses. If somebody has used it since, it stays as it is, and people get a notice.
- **A test and the recovery after a restart end in the same order** (`receivertest.goOn`): the receivers are given back,
  `player.Returned` notes what the zones do, late receivers that answer are restored, and links come back. Links come last,
  because yamusi doesn't restore receivers that it uses. Until then, people can already choose something else with a remote.
- **A link is dropped in silence only if people certainly changed the zone** (`Player.judge`). Otherwise, it comes back, or
  people get a notice. What yamusi knows of a receiver doesn't count anymore from the moment it begins to restore it, unless
  that works. A zone that nobody knows about and that plays something stays as it is. If only the other end of a link
  changed, nobody touched the zone.
- **Limits of zones count, but do not disturb doesn't.** Somebody starts a test on purpose, and the page says so.
- **The end of the program shortens restoring to 6 seconds.** `runMusic` waits for that before it ends the house.
- **A test and a restore of a backup exclude each other** (`receivertest.Block`, `backup.Options.Hold`).
- **The web app keeps nothing about the test.** So a reload loses nothing, and any browser can answer or stop it. `State.test`
  shows `TestBanner` on all other pages. Controls stay usable, and the refusal appears as a message.

## State and live updates

`GET /api/v1/state` returns `model.State`. `GET /api/v1/events` is an SSE stream: event `state`
with a full `model.State` on every change (coalesced to at most 5 per second), plus `library`
for scan progress and `changed` with `{topic}` when a list such as `playlists` should be fetched
again. A full snapshot keeps clients simple: no merging, no missed deltas. `liveState` in
`cmd/yamusi/state.go` puts the state together.

## Web app

Everything is in `web/src`. Pages only use what `lib` offers:

- **State:** `house` holds what the server says. `selection` holds the zones of this tab. `player` is
  what these zones play. None of them guesses. Only sliders and favorites show a change before the
  server does.
- **`actions` does everything that changes zones or music.** It asks where to play, asks the questions of
  conflicts, shows errors, and offers Undo. Pages never call those routes themselves.
- **Long lists** use `paged` and `VirtualList`, which load pages on demand and keep only visible rows.
  `paged` keeps recent lists, so that Back returns to the same place. `resource` and `Loaded` load
  single things.
- **Follow `changed` with `live.onChanged`.** The server doesn't repeat what a tab missed while it was hidden or
  offline, so the handler also runs after a gap.
- **Songs that people put in order** (`lib/sorting`) are in the queue and in playlists. A move shows before the
  server confirms it. `MovableList` applies its own moves to pages that don't have them yet, so rows never jump
  back. The queue goes by its version. Playlists have none, so `EntryList` loads again only after its moves are done.
  Only the pages on the screen follow the server, so a place elsewhere is looked up there before a move is sent.
- **`playlists` puts songs into playlists.** Menus only call `playlists.add`. `PickerDialog` asks for the rest.
- **Stations** (`lib/stations.ts`) are saved ones or found ones. Both play through `actions.play`.
- **The tuner** plays through `POST /receivers/{id}/tuner/tune` and not `/play`, because zones that hear it already
  must stay together. `actions.play` does that for items of the kind `tuner`. The Tuner page can show another
  receiver's tuner, when a selected zone follows that receiver.
- **Station search** asks servers that can be slow, so an old answer goes away after a moment instead of looking like
  the new one.
- **Inputs and presets** are both in `InputGrid`, so every source is in one place.
- **Sound** has no list of settings in the app. `SoundControls` shows what the server lists, and loads it again when
  the zone's `soundVersion` changes. 0 means that the zone has none.
- **`announcer`** (`lib/announce`) takes an announcement from the microphone or a file to the zones. `AnnounceDialog`
  shows its steps. Each recording is uploaded without a name first, so people listen to what the server made of it, and
  an upload that failed can be sent again. Browsers offer the microphone only over HTTPS and on localhost.
- **`upload`** (`lib/api/upload.ts`) sends large files with their progress, because `fetch` can't, and `api` gives up
  after 90 seconds.
- **`automation`** opens the forms of schedules, scenes, groups, and receivers from any page. `Editors` in `App` shows them,
  as modals, so that nobody takes the zone list beside a page for the zones of the form. They stay when a tablet turns,
  although the zone list moves.
  What opens above a form, such as `ContentPicker`, stands outside of its `<form>`. Otherwise, Enter in a search field sends the form.
- **`pages/automation`** has what both forms share. `ContentPicker` finds everything that can play. Its words go to
  `GET /search`. Only the presets of receivers are compared in the browser, because the server would have to ask the receivers.
  `kinds.ts` knows what each kind can do, such as shuffle, and `plan.ts` turns a form into a request and back. The
  server's sentences appear next to the field that `placeOf` finds for them. A test compares it with
  `internal/schedule/check.go`.
  Lists of schedules and scenes load again for all `contentTopics`, because the server doesn't announce that
  something they play was renamed or deleted. Saving what someone else deleted meanwhile makes it anew (`saveOr`).
- **`times.ts`** writes days and times. The words are English. The order, the first weekday, and 12 or 24 hours follow
  the browser's region.
- **Menus keep the entries that they opened with,** because another song can take the row meanwhile. An entry
  must hold the song that it works on, and not read a prop when it runs.
- **Letters:** `LongList` adds letters to jump to. They come from `GET /library/letters`, because the app
  knows only the pages that it loaded.
- **Pages** are registered in `pages/index.ts`, with the navigation. The queue isn't in it: `QueueButton` in the player bar
  opens it, and goes back with `router.back`, which never leaves the app.
- **One search field** (`pages/search`) is above every page. Phones have a page for it. `searching` reads the words and the
  scope from the address, `/search?q=…&in=playlists`, and `scopeOf` takes the first scope from the page. The answer holds
  every scope, so another one needs no request. To add a scope, add it to `scopes.ts` and `Results`.
- **Long lists in the results open one by one** (`finder.open`), so that more folders don't push away the songs above.
- **A page with a search of its own takes over the field** with `searching.take`, as Find stations does for Radio Browser.
  No other page may send words there, and people get there only with a button that says "online". A scope that people
  chose wins over the page's search, also after a return to the page.
- **Page frame:** every page starts with `PageHeader`, which also names the browser tab. `Loaded`, `EmptyState`,
  and `Waiting` show single things, nothing, and slow answers.
- **What covers the page**, such as the player, closes when `router.visits` changes. It counts each time that someone goes
  somewhere, also to the page that is behind it already. `Editor` asks first if changes would be lost.
- **After slow requests**, dialogs and pages ask `mounted` before they close something or go to a page. The person can be
  elsewhere by then.
- **After an update of the server**, the page reloads as soon as nobody has a form open or types (`lib/update.ts`).
- **Installed app:** the browser reads `manifest.webmanifest`, and `sw.js` shows `offline.html` when yamusi can't be reached.
  `install` offers the installation in Settings. Browsers allow both only over HTTPS and on the same computer.
- **Colors** are the tokens in `app.css`. `.light` makes a light card, such as a question, in both themes.
  `schemes.css` has the other color schemes, and says what a new one needs. `data-scheme` picks one, also for a single element.

## Songs that can't be read

- **The table `unreadable_songs` is the list for people.** When a scan reads such a file again is only in memory
  (`Service.rejects`), so each start of yamusi tries them all once more.
- **A file leaves the list** when it can be read, when a walk is sure that it is gone, or when it is again as the library knows
  it. A share that is away changes nothing.
- **"Try again" is a scan request with `retry`**, so progress, stopping, and shares that are away work as in any scan.
- **Reasons are words in the database and API** (`model.Unreadable*`). `web/src/pages/settings/unreadable.ts` has the text.
- **The list isn't in backups**, because a scan makes it again.

## Pictures

`GET /api/v1/art/{kind}/{id}` serves pictures to the web app. Each `artUrl` ends in `?v=` and a
number that changes when pictures do, so a page that is open shows a new cover. Clients add
`&size=`. An `artUrl` doesn't promise a picture: 404 means there is none.
`artwork.Service.LinkTracks` and its siblings fill in the addresses.

`GET /api/v1/receivers/{id}/art` passes on the cover of what a receiver plays by itself, because browsers
can't fetch it over HTTPS and receivers dislike parallel requests.

`GET /api/v1/stations/{id}/art` serves the pictures of stations. Yamusi fetches them from the stations' websites, only
at public addresses, and makes new JPEGs of them.

## Radio

A station from Radio Browser can play without being saved. Its ID is `rb-` and Radio Browser's UUID. What played is
noted in `heard_stations`, so it can play again after a restart, without Radio Browser. `confirmed_at` is the age of
its address, and `heard_at` only when it played last. A saved station has an ID of
its own, and that one as `foundId`. Everything that contacts
Radio Browser first checks the setting `radioSearch`.

People can enter the address of a station at home. Addresses that strangers choose must be public: those from Radio
Browser, and all that a server on the internet redirects or links to. `internal/media/guard.go` checks each
connection. FFmpeg opens the addresses of HLS stations by itself, through a proxy in yamusi. Once a server on the internet
has answered one of its runs, that run reaches no address at home anymore. Yamusi tries at most 20 addresses to open a station, because playlists can name each other forever.

## Media URLs

Receivers fetch `http://<media base>/media/<signature>/<kind>/<id>...` over plain HTTP. The
signature is an HMAC, so the media path needs no login. The base address is `YAMUSI_MEDIA_URL`, or
the local address that routes to that receiver.

## Testing

`internal/musiccast/sim` runs fake receivers from captured capability reports. They speak YXC,
AVTransport, and UDP events, enforce the one-player rule, fetch the media they are told to play,
and advance time. `yamusi simulate` runs them for hand testing; tests start them in-process. Linked receivers
need different IP addresses, so `simulate` uses 127.0.0.1 and 127.0.0.2 on Linux, and can't link elsewhere.

`make e2e` runs `web/e2e/run.js`: the built program, simulated receivers, a tiny generated library, and a real
browser, on free ports. It needs an installed Playwright and is skipped without one. Its steps build on each
other. `web/e2e/station.js` is a radio station that needs no internet. It uses the computer's network address, because
yamusi refuses loopback, and its steps are left out on a computer without one.

`scripts/demo-music DIRECTORY` creates 40 made-up albums in many formats, for hand testing and
screenshots. It takes about a minute.
