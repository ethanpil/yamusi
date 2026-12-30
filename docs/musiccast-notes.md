# MusicCast protocol notes

What we know about receiver behavior, and how sure we are. **C** = confirmed in Yamaha's
documents or open source clients. **U** = unverified on real hardware; test with
**Settings** > **Receivers and zones** > **Test receivers**, or with `yamusi check` while yamusi is off.

## Discovery and control

- SSDP M-SEARCH for `urn:schemas-upnp-org:device:MediaRenderer:1`, fetch `LOCATION`. A MusicCast
  device has manufacturer "Yamaha Corporation" and an `X_yxcControlURL` of
  `/YamahaExtendedControl/v1/`. Read the AVTransport control URL and version from the same XML.
  Don't hardcode port 49154 or service version 1. (C)
- YXC is plain HTTP on port 80 with JSON answers. `response_code` 0 means OK. No
  authentication on any model we know. (C)
- `system/getFeatures` lists zones, `func_list`, `input_list`, and `range_step`. Tolerate
  unknown values. `getStatus.disable_flags` marks what is inoperable right now. (C)

## Events

- Any request with headers `X-AppName: MusicCast/<name>` and `X-AppPort: <udp port>` subscribes
  that IP for 10 minutes. Renew every 5. (C)
- UDP JSON holds changed values per zone plus `*_updated` flags that mean "fetch again".
  Packets get lost, and can be invalid UTF-8, so poll too: about 10 s idle, 5 s when active. (C)
- One subscription per client IP. Home Assistant on the same host steals it. Polling must be
  enough by itself. (C/U)

## One network player per receiver

- All `play_info_type: netusb` inputs share one player: server, net_radio, spotify, airplay,
  bluetooth, usb, mc_link, and services. Choosing one in Zone 2 switches Main too, if Main is
  on another of them. (C)
- RX-A6A Main, Zone 2, and Zone 3 can select `server`. Zone 4 is HDMI only. (C)
- RX-S602 Zone 2 has tuner, av3, audio2, audio3, and aux only. Party mode
  (`system/setPartyMode?enable=true`) is the documented way to send Main's music there. (C, sound U)
- Party mode turns on Zones 2 and 3 of an RX-A6A too (from a comment in aiomusiccast). That matters
  for "never change unselected zones". Party volume and mute endpoints are guesses. (U)
- `main_sync` makes Zone 2/3 follow Main without the network. (C)

## Tuner, presets, and modes

- Tuner frequencies are in kHz. Presets belong to all bands (`common`) or to each (`separate`), as
  `getFeatures` says. For `switchPreset`, the input must be the tuner already. (C)
- Recalling a preset of the tuner or network player also changes the input of the zone. (C)
- All network inputs share one list of presets. The result of storing one comes only as the event
  `preset_control`. (C)
- `toggleShuffle` and `toggleRepeat` go to the next mode. Choosing one needs API version 1.19. (C)
- `link_audio_delay` has no effect while `link_control` is `stability`. (C)

## Playing a URL

1. Power the zone on and wait until `getStatus` says so. The first stream from standby can fail.
2. `setInput?input=server&mode=autoplay_disabled`.
3. AVTransport `Stop`, `SetAVTransportURI` with DIDL-Lite, then `Play`. (C)

- `SetNextAVTransportURI` works, but receivers sometimes drop the next item and go idle. Keep
  a watchdog that starts the next track itself. (C, from Music Assistant)
- `Pause` on pushed streams is unreliable; `Stop`, then start again at the position, works. (C)
- Seek by starting again at an offset. (C)
- Track changes show as `netusb/getPlayInfo` and as `GetPositionInfo`/`GetMediaInfo`. (C)
- AVTransport requests need `User-Agent: MusicCast/... (iOS)`, or Main switches to `server` on Play.
  (from a comment in aiomusiccast)
- `Play` right after standby can be accepted and ignored. Retry it.
- `getListInfo` can take 30 s, and the receiver answers nothing else meanwhile.
- "DMC Control" must be enabled on the receiver. (C)
- HTTPS URLs may fail, live titles are ignored, and HE-AAC may not decode. Proxy everything over
  plain HTTP. (C/U)
- MP3 starts radio fastest (about 1 s; WAV and FLAC took about 11 s on an RX-V485). (reported)

| Format | RX-S602 | RX-A6A |
|---|---|---|
| WAV, AIFF (16/24/32-bit integer) | 192 kHz | 384 kHz |
| FLAC (16/24-bit) | 192 kHz | 384 kHz |
| ALAC | 96 kHz | 96 kHz |
| MP3, WMA, AAC | 48 kHz | 48 kHz |
| DSD | 11.2 MHz | 11.2 MHz |

Ogg and Opus aren't supported. DSD can't be linked. DSD and 352.8/384 kHz don't reach A6A Zones
2 and 3 without main sync. When in doubt, convert to 48 kHz FLAC.

## Linking receivers (distribution)

1. Random 32-hex `group_id`.
2. POST `dist/setClientInfo` to each client: `{group_id, zone:[...], server_ip_address}`.
3. POST `dist/setServerInfo` to the leader: `{group_id, zone, type:"add", client_list:[ip...]}`.
4. GET `dist/startDistribution?num=N` on the leader. `N` is the number of clients already linked in
   the whole house before this change, so 0 for the first group.
5. Poll `dist/getDistributionInfo` until `status` is `working`. This can take minutes on 2018+
   models in `standard` or `stability` link control; `speed` is faster. (C)

- The leader zone must be in `distribution.server_zone_list` (A6A: main, zone2. S602: main).
- Client zones need input `mc_link`. S602 Zone 2 doesn't have it.
- A group being built can't be canceled: `stopDistribution` and `setServerInfo` fail until it is
  done. Wait and retry.
- Changing the leader's input changes what clients hear. A client that leaves `mc_link` keeps its
  `group_id` until both sides are cleared.
- Join: after `setClientInfo`, also set the client zone's input to `mc_link`. At most 9 clients per
  `setServerInfo` request.
- Check `role` and `group_id` together; role is sometimes wrong.
- To remove a client: `setClientInfo` with an empty `group_id` on it, `setServerInfo` with
  `type:"remove"` on the leader, then `startDistribution`. To dissolve: `stopDistribution`, then
  `setServerInfo` with an empty `group_id`.
- All zones of one device belong to the same group. (C)
- `airplay` and `mc_link` have `distribution_enable: false`.
- One project claims pushed audio doesn't distribute, against the capability report. (U)

## Models

`internal/musiccast/sim/fixtures` holds real reports from an RX-A6A (firmware 2.27) and an
RX-S602 (firmware 1.52), with identifiers replaced. Never commit real device IDs, serial
numbers, or UUIDs: this repository is public.
