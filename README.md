# yamusi

Yamusi is a self-hosted server and web app for Yamaha MusicCast receivers. It plays your own music library, radio, and
inputs in the zones you choose, and replaces Yamaha's app for everyday use.

![Library in yamusi on a desktop computer, with two zones selected and playing](docs/images/desktop.webp)

<p>
  <img src="docs/images/phone.webp" width="32%" alt="Home on a phone, with scenes and recently added albums">
  <img src="docs/images/schedules.webp" width="32%" alt="Schedules on a phone">
  <img src="docs/images/announce.webp" width="32%" alt="Recording an announcement on a phone">
</p>

- **Zones:** select one zone, a group, a whole receiver, or everything. Yamusi links them, and never changes the
  others without asking.
- **Library:** albums, artists, songs, genres, folders, playlists, and favorites, with instant search. It's designed for
  200,000 songs, and never changes your files.
- **Sources:** internet radio, the tuner, HDMI, Bluetooth, and all other inputs of your receivers.
- **Automation:** scenes, schedules, sleep timers, and spoken announcements.
- **Reliability:** queues live on the server, so music goes on when you close the browser, and queues survive a restart.

The first version was tested with simulated receivers, modeled on the RX-A6A and the RX-S602. If something doesn't work
with yours, [run the receiver check](#check-your-receivers) and report the result.

## Installation

You need:

- One or more MusicCast receivers, already set up on your network with Yamaha's app. That app is also still
  needed to sign in to streaming services.
- A computer on the same network that is always on. For Docker, use Linux, because finding receivers needs host
  networking.
- Your music in a folder, on a local disk or a mounted network share.

### Install with Docker

1. Create a directory for yamusi, and download the Compose file into it:

   ```sh
   mkdir yamusi && cd yamusi
   curl -fsSLO https://raw.githubusercontent.com/ethanpil/yamusi/HEAD/docker-compose.yml
   ```

1. In `docker-compose.yml`, set `TZ` to your time zone, such as `Europe/Berlin`, and replace `./music` with the path of
   your music. Schedules use this time zone.
1. If user and group 1000 can't read your music, set `user` in the same file to those that can, such as `"1026:100"`.
1. Set an admin password. In the same directory, create a file named `.env` with this line, and keep the single quotes:

   ```sh
   YAMUSI_ADMIN_PASSWORD='choose-your-own-password'
   ```

   The password can't contain `'` or `\`. Without a password, everyone on your network can use and change yamusi.
1. Start yamusi:

   ```sh
   docker compose up -d
   ```

1. Open `http://ADDRESS:8480`, where `ADDRESS` is the address of your server. Yamusi finds your receivers and
   scans your music by itself.

To update, run `docker compose pull && docker compose up -d`.

To change `user` after the first start, also give the new user yamusi's data, such as for `1026:100`:

```sh
docker compose stop
docker run --rm --user 0 --volumes-from yamusi --entrypoint chown ghcr.io/ethanpil/yamusi -R 1026:100 /data
docker compose up -d
```

The image is for amd64, arm64, and armv7, so it also runs on a Raspberry Pi.

### Install on Unraid

The template [unraid/yamusi.xml](unraid/yamusi.xml) fills in Unraid's form for you.

1. In Unraid, open the terminal and download the template:

   ```bash
   curl -fsSL -o /boot/config/plugins/dockerMan/templates-user/my-yamusi.xml https://raw.githubusercontent.com/ethanpil/yamusi/HEAD/unraid/yamusi.xml
   ```

1. Go to **Docker** > **Add Container**, and select **yamusi** as the template.
1. In **Music**, enter the path of your music share, such as `/mnt/user/Music`.
1. Optional: Enter an admin password. You can also set one later in yamusi.
1. Click **Apply**, and then open `http://SERVER_IP:8480`.

Yamusi runs as user 99 and group 100, which own Unraid's shares. Schedules use the time zone of your Unraid server. For your own
HTTPS certificate and other settings, turn on **Advanced View**.

### Install a program

1. Install [FFmpeg](https://ffmpeg.org/download.html). Yamusi needs `ffmpeg` and `ffprobe`.
1. Download the file for your system from the [latest release](https://github.com/ethanpil/yamusi/releases/latest), and
   extract it.
1. Start yamusi in that directory:

   ```sh
   TZ=Europe/Berlin ./yamusi serve -data-dir ./data -music-dirs /path/to/music
   ```

1. Open `http://localhost:8480`, and set a password in **Settings**.

The programs for macOS and Windows aren't signed, so these systems warn you when you first start them. Keep the data directory on
a local disk, because the database can break on a network share.

### Build from source

You need Go 1.27.5 or later, Node.js 24.15 or later, Make, and FFmpeg.

```sh
git clone https://github.com/ethanpil/yamusi.git
cd yamusi
make web build
./bin/yamusi serve -music-dirs /path/to/music
```

## Usage

### Play music

1. Under **Zones**, tap a zone or group. Tap **+** to add more zones. On a phone, tap **Choose zones** first.
1. Tap play on an album, song, folder, playlist, or station.

If this would change zones that you didn't select, yamusi asks first. **Undo** brings back what played before. It also
takes back changes of the queue.

To move the music to other zones, open the player, tap **Move**, and choose the zones. The song goes on there at the same
place, with its queue. This works for music that yamusi plays, but not for inputs such as HDMI or for music from another app.

### Put yamusi on your home screen

Yamusi then opens like an app, without the browser around it.

- **iPhone and iPad:** In Safari, open the **Share** menu, and tap **Add to Home Screen**. This also works over plain HTTP.
- **Android and computers:** Open yamusi over [HTTPS](#use-https), then tap **Settings** > **Install app**. Your
  device must trust the certificate. Over plain HTTP, the browser only makes a shortcut.

The app still needs your home network. Away from home, it tells you so.

### Start everything with one tap

1. Play what you want in the zones you want, and set their volumes.
1. Select these zones, and tap **Save as scene** below the zone list.

The scene is now a button on **Home**.

### Wake up with music

Open **Schedules**, and tap **New schedule**. Choose what to play, zones, days, and a start time. **Fade in** raises the
volume slowly.

### Make an announcement

Select zones. Then hold **Announce** and talk, and let go to send. The music goes on afterward.

Browsers allow recording only over HTTPS, or on the computer that runs yamusi. You can upload audio files without it.

### Use HTTPS

Open `https://ADDRESS:8480`. The port is the same as for HTTP. Yamusi makes its own certificate, which browsers don't know, so
they warn you the first time. Continue to the page, for example with **Advanced** > **Proceed** in Chrome.

To use your own certificate without a warning, set these variables:

```sh
YAMUSI_TLS_CERT=/certs/cert.pem
YAMUSI_TLS_KEY=/certs/key.pem
```

Plain HTTP stays on, because receivers need it.

### Move to another computer

1. Open **Settings** > **Backup**, and tap **Download backup**.
1. On the other computer, install yamusi, add your music, and wait until the scan is done.
1. In the same place there, tap **Restore from file**.

Backups don't contain music, passwords, or API tokens.

### Control yamusi from other apps

Create a token under **Settings**, and send it with each request:

```sh
curl -H 'Authorization: Bearer YOUR_TOKEN' http://ADDRESS:8480/api/v1/state
```

The API is described in [`api/openapi.json`](api/openapi.json).

### Check your receivers

This tests what your receivers really do. It plays quiet beeps, also in zones with do not disturb, and asks what you hear.

Open **Settings** > **Receivers and zones**, and tap **Test receivers**. Music stops, and you can resume it afterward. Schedules and sleep
timers that are due during the test come after it. A schedule that is more than 5 minutes late by then is left out.

At the end, copy or download the report. It hides names, addresses, and serial numbers.

If yamusi isn't installed or doesn't start, run the test as a command. Stop yamusi first, because both use the same ports. The
test skips receivers that are still linked, so stop the music in all zones before that.

```sh
docker compose stop
docker compose run --rm yamusi check
docker compose up -d
```

The report hides the same unless you add `-verbose`.

### Try yamusi without receivers

On Linux, start two simulated receivers, and connect yamusi to them in another terminal:

```sh
./yamusi simulate
```

```sh
./yamusi serve -discovery=false -receivers 127.0.0.1:8481,127.0.0.2:8482 -music-dirs /path/to/music
```

### Commands

| Command | Description |
|---|---|
| `serve` | Runs the server. This is the default. |
| `check` | Tests your receivers and prints a report. |
| `simulate` | Runs fake receivers to try yamusi with. |
| `reset-password` | Removes a forgotten admin password. |
| `healthcheck` | Asks the running server whether it works. |
| `version` | Prints the version. |

### Configuration

Set options as flags or environment variables. A flag wins over its variable. All of them are optional, and there is no
configuration file. You can change everything else in the web app.

| Flag | Environment variable | Default | Description |
|---|---|---|---|
| `-data-dir` | `YAMUSI_DATA_DIR` | `./data` | Directory for the database, caches, and recordings. |
| `-music-dirs` | `YAMUSI_MUSIC_DIRS` | — | Music folders to add on first start, separated by `:`, or by `;` on Windows. |
| `-receivers` | `YAMUSI_RECEIVERS` | — | Receiver addresses to add at start, separated by commas. |
| `-discovery` | `YAMUSI_DISCOVERY` | `true` | Search the network for receivers. |
| — | `YAMUSI_ADMIN_PASSWORD` | — | Admin password for the first start. Change it in **Settings** afterward. There is no flag, because other users of the computer could see it. |
| `-admin-password-file` | `YAMUSI_ADMIN_PASSWORD_FILE` | — | File that holds the admin password, such as a Docker secret. Use instead of YAMUSI_ADMIN_PASSWORD. |
| `-http-addr` | `YAMUSI_HTTP_ADDR` | `:8480` | Address for the web app, the API, and media, as [host]:port. It answers HTTP and HTTPS. |
| `-https-addr` | `YAMUSI_HTTPS_ADDR` | — | Another address, only for HTTPS, as [host]:port. |
| `-tls-cert` | `YAMUSI_TLS_CERT` | — | PEM certificate file for HTTPS. A renewed file is picked up without a restart. Yamusi makes its own if empty. |
| `-tls-key` | `YAMUSI_TLS_KEY` | — | PEM private key file for HTTPS. |
| `-media-url` | `YAMUSI_MEDIA_URL` | — | Base URL receivers fetch media from, such as http://192.0.2.10:8480. Found automatically if empty. |
| `-event-port` | `YAMUSI_EVENT_PORT` | `41100` | UDP port for receiver events. |
| `-allowed-hosts` | `YAMUSI_ALLOWED_HOSTS` | — | More host names to answer to while no password is set, such as music.example.com, separated by commas. |
| `-trusted-proxies` | `YAMUSI_TRUSTED_PROXIES` | — | IP addresses or ranges of reverse proxies that report the client's address in X-Forwarded-For, separated by commas. |
| `-ffmpeg` | `YAMUSI_FFMPEG` | `ffmpeg` | FFmpeg program name or path. |
| `-ffprobe` | `YAMUSI_FFPROBE` | `ffprobe` | FFprobe program name or path. |
| `-log-level` | `YAMUSI_LOG_LEVEL` | `info` | Least severe messages to log: debug, info, warn, or error. |
| `-log-format` | `YAMUSI_LOG_FORMAT` | `text` | Log format: text or json. |

In the Docker image, `YAMUSI_DATA_DIR` is `/data`, and `YAMUSI_MUSIC_DIRS` is `/music`. `TZ` sets the time zone of schedules
everywhere.

<details>
<summary>Flags of <code>check</code> and <code>simulate</code></summary>

`yamusi check`:

| Flag | Default | Description |
|---|---|---|
| `-event-port PORT` | `41100` | UDP port for receiver events. |
| `-file FILE` | — | Music file to play instead of beeps, at least a minute long. |
| `-host ADDRESS` | — | Receiver address. Repeat it for more. Searches the network if not given. |
| `-listen ADDRESS` | `:8480` | Address that receivers fetch music from, as [host]:port. |
| `-verbose` | — | Show names, addresses, device IDs, and whole errors. Don't publish that report. |
| `-volume PERCENT` | `40` | Volume in percent, up to 60. |
| `-yes` | — | Run without questions, and skip what somebody must hear. |

`yamusi simulate`, mostly for developers:

| Flag | Default | Description |
|---|---|---|
| `-addr ADDRESS` | `127.0.0.1` | IP address of the receivers. If it starts with 127, the second one uses the next address on Linux. |
| `-answer-delay TIME` | — | Time before every answer. |
| `-drop-events` | — | Lose all events. |
| `-drop-next TIMES` | — | Stop instead of playing the next song, this many times. -1 means always. |
| `-fail-links TIMES` | — | Fail to link this many times. -1 means always. |
| `-hide-leader TIMES` | — | Say "none" instead of the role of a leader, this many times. -1 means always. |
| `-ignore-play TIMES` | — | Accept a song but play nothing, this many times. -1 means always. |
| `-ignore-seek` | — | Accept to seek, but go on at the same place. |
| `-link-delay TIME` | `3s` | Time that linking takes. |
| `-port PORT` | `8481` | Port of the first receiver. The second uses the next one. |
| `-power-on-delay TIME` | `2s` | Time that zones need to turn on. |
| `-refuse-pause` | — | Refuse to pause music from yamusi. |
| `-restart-on-resume` | — | Start music from yamusi again after a pause. |
| `-speed TIMES` | `1` | How many times faster music and sleep timers run. |
| `-start-delay TIME` | `1s` | Time that music needs to start. |
| `-unlink-on-input` | — | End a link when the leader changes its input. |

</details>

### Reverse proxies

Pass on the original `Host` header, and set `YAMUSI_TRUSTED_PROXIES` to the address of the proxy only. Without a password,
also add your host name to `YAMUSI_ALLOWED_HOSTS`. Receivers must still reach yamusi directly over plain HTTP.

## Troubleshooting and help

**Yamusi finds no receivers.**
Host networking must be on in Docker, and the receivers must be on the same network, not in a separate VLAN or guest Wi-Fi. If
that isn't possible, add them by address in **Settings**, or with `YAMUSI_RECEIVERS`.

**Yamusi controls receivers, but they play nothing.**
Receivers fetch the music from yamusi on TCP port 8480, and send news to UDP port 41100. Allow both in your firewall. If
the server has several network addresses, set `YAMUSI_MEDIA_URL` to the one that receivers can reach.

**Music from a network share is missing.**
Mount the share on the server before yamusi starts. Add each share as its own music folder. If one is disconnected, yamusi then
keeps its songs in your playlists until it's back.

**Some songs are missing.**
Open **Settings** > **Music folders**. If yamusi couldn't read some files, a row such as "63 songs can't be read" opens the list
with the reasons. Fix the files or their permissions, then tap **Try again**.

**You forgot the password.**
Run `docker exec yamusi yamusi reset-password`, or `yamusi reset-password` with the same data directory. If
`YAMUSI_ADMIN_PASSWORD` is set, that is the password again.

For other problems, [open an issue](https://github.com/ethanpil/yamusi/issues). Add the version, your receiver models, the
report of the receiver test, and the log (`docker logs yamusi`). Logs can contain names and addresses from your network, so read them first.

## Contributing

1. Read [the design](docs/design.md), [the architecture](docs/architecture.md), and the
   [rules for texts](docs/ui-text.md).
1. Run `make dev` for a server and web app that reload when you change them.
1. Before you open a pull request, run all checks:

   ```sh
   make web build test lint
   make e2e
   ```

   `make e2e` tries the app in a real browser, and needs Playwright. `make help` lists all commands.

[docs/releasing.md](docs/releasing.md) explains releases.

## License

[MIT](LICENSE). The licenses of included software are in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).
