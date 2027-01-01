# Yamusi: notes for developers and LLMs

Self-hosted MusicCast server and controller. Go server with an embedded Svelte app.

- What and why: [docs/design.md](docs/design.md), approved by the owner. Don't drift from it silently.
- Code layout and rules: [docs/architecture.md](docs/architecture.md).
- Receiver behavior and how sure we are: [docs/musiccast-notes.md](docs/musiccast-notes.md).
- Every piece of visible text follows [docs/ui-text.md](docs/ui-text.md).

## Working on the code

- `make web build test lint` must pass before a commit. `make web` first: `build` embeds it.
- `make e2e` after changes to the web app or to actions. It uses the built `bin/yamusi`.
- `make openapi` after changing routes. A test fails when `api/openapi.json` is stale.
- `make notices` after changing dependencies. `make lint` fails when `THIRD_PARTY_NOTICES.txt` is stale.
- Releases: [docs/releasing.md](docs/releasing.md). GitHub builds nothing on ordinary pushes, by the
  owner's choice.
- Never commit real device IDs, serial numbers, or UUIDs. The repository is public.
- Changelog entries are short, in keepachangelog format.

## Decisions worth remembering

- **Svelte + Vite, not SvelteKit:** a single embedded page needs no server rendering or adapter.
- **TypeScript version:** use the one that `svelte-check` supports, not always the newest.
- **modernc.org/sqlite:** pure Go keeps `CGO_ENABLED=0`, so cross-compiling stays simple.
- **One SQLite writer connection:** never call a writing method inside a `write` callback. It
  waits for itself until the context ends.
- **SSE write deadlines:** Huma sets a 5-second write deadline per message and never clears it.
  Over HTTP/2 that resets idle streams. `internal/api/live.go` clears it.
- **Embedded structs in Huma inputs must be exported.** Huma skips the parameters of others
  without an error.
- **Two library signals:** `OnChanged` means that lists are out of date, `OnPictures` that covers
  may be. Clients load every cover again after the second, so a scan reports it once, at its end.
- **A scan request can name a directory and its parent**, in any order. What the walk learned about
  one must not overwrite the other, or a moved album stays twice and loses its favorites.
- **Slow files aren't damaged files.** One that takes too long is read again in the next scans, then
  after pauses that double, up to 30 days. TagLib never gets a file on which it is still stuck.
- **A retry of unreadable songs also reads the top of the music folder** (`folderRequest.again`). It otherwise reads single
  directories, and the empty directory under a disconnected share would look as if the songs were deleted.
- **Unreadable songs are saved before `judge` remembers them.** Later scans skip what it remembers, so after a failed write they
  would never get on the list. Whatever takes one off the list must also forget its reject.
- **A disk that is unmounted takes its watches along without an event.** So the library compares the
  device and inode of watched music folders every minute. Shares are left out: some look different
  each time they are connected.
- **A link to nowhere counts as deleted**, although it may lead to an unplugged disk. Its songs are
  only hidden, and are back with their favorites after the next scan.
- **Removing a music folder keeps its songs in playlists**, as missing. `lost_tracks` remembers them, and
  a file that comes back gets its old track ID again. So `playlist_entries.track_id` has no foreign key.
- **File dates are compared as nanoseconds**, also when they overflow. Files dated after 2262 would
  otherwise be read again in every scan.
- **`house.Connect` adds zones and never removes them.** Only `Release` removes zones. Only `player` may
  call them, or queues lose track of their zones.
- **Every request to a receiver takes its `turn`**, and isn't canceled halfway, because the receiver still
  works on it. The simulator's `MaxParallel` shows violations. `House.whole` gives a context for that, also when a browser leaves.
- **After a pause, the player starts the song again at the position** instead of sending "play". Receivers
  often begin anew or forget the song.
- **A stop can be the first sign of a zone that leaves.** So `player` lets the music go on in the other
  zones if one leaves within 2 seconds after the receiver stopped.
  For the same reason, `hearOut` waits that long before it takes the stop of an announcement for a pause.
- **Music that goes on without anybody asking uses `ConnectRequest.Unasked`**, or it turns on zones that
  someone just turned off.
- **Zones go back to earlier inputs quietly** (`step.quiet`). Receivers otherwise go on with the last station there, so
  "Stop" would start music.
- **Party mode hides the zones' own inputs**: receivers report Main's instead. What yamusi remembers is a
  guess, so it sets the input again after party mode ends.
- **The newest request wins by when it arrived**, not by when its songs were found (`Player.arrive`). Otherwise, a
  slow folder replaces what someone tapped after it.
- **An undo needs copies of all streams**, not only those of the selected zones. Others can move away, and
  without a copy the undo makes their zones silent.
- **Music that moves leaves its old zones last** (`step.last`), and only if a new zone works. Otherwise, a receiver that doesn't
  answer would end music that played well. `Player.Move` moves a queue entry, and `Player.Transfer` moves music.
- **An undo sends moved streams home before their new zones go back** (`goHome`). The other way around ends the stream, and the old
  zones stay silent.
- **Whatever brings songs into a queue must signal `unmeasured`**, also an old copy from an undo. Otherwise, a wrong time left stays
  on the screen.
- **Copies of a queue share the counter for versions**, and versions go up by one. An undo and the app's drags compare them.
- **`TestTheRuleOverHTTP` compares with the simulators, not with yamusi's state.** Run it with new
  `YAMUSI_RULE_SEEDS` after changes to `house` or `player`.
- **Passwords from the environment** have no flag, because other users can read command lines.
- **HTTP and HTTPS share a port** (`sharedListener`). The first byte tells them apart, and waits outside of `Accept`, so that a silent
  connection holds up nobody. Don't redirect to HTTPS or send HSTS: receivers need HTTP, and with HSTS, browsers let nobody
  get past the warning about yamusi's own certificate.
- **Yamusi's own certificate stays the same after a restart** (`config.OwnCert`), or browsers ask again. It isn't a CA, and its serial
  number is random, or Firefox shows an error that nobody can get past.
- **Host names without a password:** another website can point its own name at yamusi (DNS
  rebinding), and the browser then treats it as the same site. So `/api` answers only to IP
  addresses, local names, and `YAMUSI_ALLOWED_HOSTS` until a password is set. `/health` and
  `/media` are exempt.
- **`X-Forwarded-For` counts only from `YAMUSI_TRUSTED_PROXIES`**, or clients could dodge the limit
  on password guesses. `X-Forwarded-Proto` is believed from anyone, and only picks the cookie.
- **Never allow FFmpeg `httpproxy` or `https`** for stations. A playlist could then name a loopback
  proxy and skip the address check. FFmpeg speaks plain HTTP to yamusi's internal proxy only.
- **Mark missing files before saving found ones** in a scan, or moved songs get new IDs.
- **A sleep timer stays saved until its zone is off**, and yamusi tries again for half an hour. So whatever wakes
  a zone for a person must end a timer whose time was up (`stayAwake`), or the zone goes off again.
- **A sleep timer that waits for a song has its end saved** (`songWait.Ends`), and `sleepGrace` counts from there after a restart. So
  what `Player.SongEnds` returns must not depend on when it is asked, or zones go off hours later.
- **Whatever connects zones only for a moment needs `ConnectRequest.Brief`**, or `stayAwake` ends timers that wait for a song.
- **`stream.telling` keeps "set next" and "clear next" apart.** If one overtakes the other, the receiver plays a song that yamusi
  doesn't expect.
- **Schedules use their own loop, not gocron:** a library knows nothing of ends, restarts in the middle, missed starts, or
  zones that people took over.
- **A schedule never turns off a zone that it didn't wake.** So an input such as HDMI goes on there after the end, because
  only turning off the zone would silence it.
- **Tests of ending yamusi must let the house outlive the player**, as `runMusic` does. Otherwise, requests that clean up
  fail, and the test shows a problem that the program doesn't have.
- **A look at runs uses only a state that was read after their last change** (`schedule.tick`). An older one looks as if
  people had changed the zones.
- **Zones that return from a power cut are off, but nobody turned them off** (`chooseSwitched`). Otherwise, a waiting schedule would
  leave them out.
- **After an announcement, the house may still think that it plays**, and take it for another app's music because the stream
  is over. `player.followed` checks the address, or the zones would stay silent.
- **Give up an announcement's stream after a restart, but keep its addresses** (`interruption.said`). Otherwise, the clip that
  still plays looks like another app's music, and no zone goes back.
- **Zones that go back to silence are released together with those that are turned off** (`ReleaseRequest.hush`). One after
  the other, they block each other, or party mode ends and followers play their own inputs.
- **A zone that is on but silent may only be so because of party mode.** So `Saved.Parties` has it for every receiver, also when
  it is off, and `Restore` turns it on again last, when Main does what it did before. Yamusi's own ends with the announcement.
- **Whoever presses the party key during an announcement decides for all zones that follow.** `Restore` skips them
  (`partyMoved`), and a finished announcement is no music to protect (`RestoreRequest.Over`), or Main couldn't go back.
  Set `Over` only if zones joined. Otherwise, the steps of `Restore` run in another order, and zones hear Main in between.
- **A link in which a receiver sends or gets something for another zone is in nobody's way** when a cable input changes
  (`draft.linkedForOthers`). Ending it asked needless questions, interrupted music, and `Restore` got stuck.
- **Somebody can use the remote between a plan and its steps.** So the action's `watch` notes the inputs that its plans explain,
  and steps look again right before they change a zone that nobody selected. Any other input there is a person's choice, also
  for zones that follow Main. `Result.Before` forgets such a zone, or an undo or the end of an announcement would overwrite the
  choice. If it was the new leader, `rescue` finds another one for the rest.
- **`conclude` compares one look at the house with all moves of the action** (`action.moves`), also those of earlier attempts, and
  looks again after each `rescue`. So `Moves`, `Ended`, and what counts as yamusi's always describe the same moment. A second
  attempt is only for selected zones, because it interrupts their music and can't help silent ones.
- **Zones that `rescue` gives up on can have been leaders by then**, and yamusi forgot that it woke them (`Woken`). So `sendHome` gets
  the world from before the plan, or it would switch them to the TV instead of turning them off.
- **A zone on `mc_link` isn't always waiting for yamusi.** Another app can have linked it to something else, so look at what it hears.
- **The `watch` lasts for all attempts of an action.** Each plan needs `notice` before `expect`, or it takes what somebody just
  chose for how things were. What yamusi does itself after a problem needs `allow`, or it looks like a person's choice.
  Zones in `theirs` are no problem to report and no reason for another attempt, which would interrupt music. A plan that includes
  such a zone again takes it out of `theirs`.
- **Zones that go back are watched, too**, although a person asked for an undo. A `house.Return` lasts for all requests of a restore,
  and a zone that somebody took in between stays out (`taken`). The watch of any other action ends when it lets go of receivers,
  because another action can change them then.
- **Zones that yamusi drops when an announcement goes on from another receiver are noted** (`noteDropped`). Otherwise, it looks as if
  somebody had stopped it there, and they don't go back.
- **Every answer to a question carries the earlier ones** (`choices.String`, and `Tune` for the zones that were skipped). Otherwise, two
  questions take turns forever.
- **An answer that was on its way when the music failed says nothing about the error** (`live.keepError`). Otherwise, the error
  gets lost, and the stop looks as if somebody had paused.
- **`player.Reserve` keeps new announcements out of the zones** until the schedule has started. Otherwise, the next announcement in the
  queue begins at the same moment, and the schedule cuts it off.
- **Uploads are read with FFmpeg's `-format_whitelist`.** Otherwise, a playlist that claims to be audio reads other files of the
  server.
- **A restore must not stop the clock.** Parts take locks in `backup.Restore.Begin`, right before the transaction, and do slow
  things in `Last`. A lock in `Prepare` would hold up schedules during the safety copy.
- **A due start is compared with the schedule once more when it is noted** (`handled`), because a restore or a person can change it in
  between. Otherwise, the old plan plays, and a new date is turned off.
- **A start that waits for an announcement isn't noted, and nothing sleeps** (`Service.reserve`). It stays due, or it would go on
  with an old plan, scene, or house. Whatever else delays a start must do the same.
- **Paths in backups are `store.DiskPath`**, because JSON turns names that aren't UTF-8 into U+FFFD.
- **Tokens must be declared again where `color-scheme` changes.** The build turns `light-dark()` into
  variables that are worked out where they are declared, so `color-scheme: light` alone does nothing.
  Use the `.light` class. `npm run dev` doesn't show the problem. The same goes for `data-scheme`, so `schemes.css` names both.
- **Chrome closes a modal without asking** after several Back presses on Android. So `Modal` opens it again before `onclose`, or
  the app thinks that a form is open that nobody sees.
- **A heart counts until the song loads again** (`Actions.isFavorite`), and not until the news about it, which comes first.
- **`position: fixed` fails inside long lists**, because `VirtualList` moves its rows with `transform`.
  Use the top layer (`popover` or `dialog`), as `Menu` does.
- **The playlists `favorites` and `songs` are built into `store.TrackIDs`.** A resolver for people's own
  playlists must pass these two on.
- **Messages need a `ToastList` in every modal that stays open**, because a modal makes the rest of the
  page unreachable.
- **A new state arrives for every change in the house.** An `$effect` that reads `stream.queue.version` directly
  runs each time. Put the value in a `$derived` first, or a volume change ends someone's drag.
- **Zone rows keep their height when the song changes**, because the list must never move under a finger. So
  what a zone plays is always one line.
- **Volume sliders wait for a sideways movement on touch screens.** They jump to the finger at once, so
  scrolling the zones would change the volume. See `Slider`.
- **Selecting a zone moves the rows below**, because of its volume slider. `steady` and `.arriving` drop the
  second tap of a double tap, or it would hit another zone, a volume, or an answer in a dialog.
- **The Announce button opens a dialog while a finger is still down**, so it listens for the end of the press on the window. A
  release sends only after a real hold. After a tap, a question for permission, or a canceled press, people must tap Send.
- **The browser gets replaced addresses late** (`Router.go`), because Safari refuses more than 100 changes in 10 seconds, or 30
  in older versions. So read the address from `router`, never from `location`.
- **Playwright isn't an npm dependency**, because it downloads browsers. `make e2e` uses an installed one.
- **`make e2e` must not contact Radio Browser**, which volunteers run. It turns the search off before it opens
  "Find stations".
- **The search shows a folder's parent only if names repeat.** Most folders are called like their album, so `make e2e` needs
  `exact: true` for album links.
- **"No matches" shows only if it's true for the words on the screen.** The last answer stays until the next one is here, so that
  nothing flickers, and it can belong to longer words.
- **Addresses that strangers choose must be public.** That covers station pictures, covers that services and stations
  give a receiver, stations from Radio Browser, and whatever a server on the internet redirects or links to. Many devices
  at home, receivers included, take commands as plain requests. Only people and media servers at home (the input
  "server") may name an address at home (`media/guard.go`).
  Each run of FFmpeg has one `trail` for all its requests, or an HLS station could lead back home.
- **`fold` is stored** in sort keys and the search index. After a change to it, old databases need a new scan.
- **Delete databases from before raw tags and Hebrew prefixes were stored** (`raw_tags` in `0002_library.sql`), and scan
  again. Nothing was released by then, so there is no migration.
- **Some articles count when sorting** ("die", "i", "los", "las"), because they are also words or places in English.
- **TagLib can't open names that aren't UTF-8**, so `tags` gives it a link with a plain name (`utf8Path`).
- **Tags aren't repaired in the package `tags`**, although it reads them. One file can't tell what a short name means, and a
  scan can read a single file. A repair must depend only on the directory's files, or one artist becomes two.
- **Don't guess encodings more boldly in `charset`.** Italian and French tags must never change. Some short Hebrew
  tags stay broken for that. Test changes with word lists: "CAFÉ’S" and "Spaß…" are also valid UTF-8 when read as
  Windows text, and Russian in small letters uses the bytes of Hebrew.
- **`dir="auto"` doesn't skip isolated names**, so a sentence that starts with one must not have it.
- **`.clip` uses `overflow: clip`**, because `hidden` cuts vowel points and stacked accents.
- **Releases carry the source code of TagLib**, because it is LGPL and compiled into the program. Its version
  is in `scripts/release`, and must match the one inside go-taglib.
- **A backup part must never call a writing store method in `Apply`**, or it waits forever for its own transaction.
- **Track IDs for songs that a backup knows but the library doesn't are reserved** (`ReserveTrackIDs`), so that no new song gets
  them. `lost_tracks` may hold songs that no playlist has, if they were favorites or played.
- **Every time in a backup goes through `backup.CheckTimes`.** One after the year 9999 can't be JSON again, and then all
  backups and restores fail.
- **Receivers in a backup have IP addresses only.** Yamusi connects to them, and a backup can come from a stranger.
- **Answers to questions can be old**, or belong to another question. So `house` drops zones with do not disturb from them
  (`choices.avoiding`), and nothing may trust an answer to name only zones that the question had.
- **Times of schedules are the server's wall clock**, also in the web app. It never turns them into a `Date` of the browser,
  which can be in another time zone. The page then shows the server's time.
- **A schedule keeps its place in the list when it is turned off or skipped once.** `order.ts` works out when it would start,
  so the switch doesn't move away under a finger.
- **A copy of a schedule opens as a form and isn't saved yet**, because it would overlap with the original.
- **The selection waits for a fresh state before it expires** (`House.fresh`). After a sleep, the last state may still say that
  music plays, so only the next one can tell whether to clear the zones or keep them.
- **Starting a scene or schedule leaves the selection alone**, or the next tap would play in zones nobody selected.
- **While receivers are tested, `house` refuses all requests and freezes its state** (`Lend`). A fresh state would delete sleep
  timers and what zones go back to. New code that talks to receivers must go through `request` or `push`, or call `enter` right
  before each request. Commands that hide request errors also need `job`.
- **A receiver test saves what to restore before it changes anything**, because container updates kill the program often. The next
  start then finishes, and nothing may play before that, or an alarm would be turned off after a minute.
- **A receiver that was away at the end of a test is restored only if its volumes and inputs are still those of the test or from
  before**, because people may have used it since. A zone that is off by then stays off.
- **`house.Saved` can't tell yamusi's live music from finished music.** Ask the player's streams (`hasMusic`), or a link that comes
  back after a receiver test takes the zone away from new music.
- **The service worker (`web/public/sw.js`) only shows a page when yamusi can't be reached.** It never keeps the app or answers
  of the API, or people would see an old version after an update. Change `cacheName` when one of its files changes.
