<script lang="ts">
  // The full player: everything about what the selected zones play.
  import { direction } from '$lib/bidi';
  import { actions } from '$lib/actions.svelte';
  import { api, call } from '$lib/api/client';
  import { clock } from '$lib/clock.svelte';
  import { clockTime, facts, length, quality, spokenTime } from '$lib/format';
  import { house, titleOf } from '$lib/house.svelte';
  import { player } from '$lib/player.svelte';
  import { resource } from '$lib/resource.svelte';
  import { router } from '$lib/router.svelte';
  import { selection } from '$lib/selection.svelte';
  import SoundSheet from '$lib/sound/SoundSheet.svelte';
  import { isFound } from '$lib/stations';
  import { toasts } from '$lib/toasts.svelte';
  import Cover from '$lib/ui/Cover.svelte';
  import FavoriteButton from '$lib/ui/FavoriteButton.svelte';
  import { glyphs, solids } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import IconButton from '$lib/ui/IconButton.svelte';
  import Line from '$lib/ui/Line.svelte';
  import Modal from '$lib/ui/Modal.svelte';
  import Sheet from '$lib/ui/Sheet.svelte';
  import Slider from '$lib/ui/Slider.svelte';
  import ToastList from '$lib/ui/ToastList.svelte';
  import VolumeControl from '$lib/zones/VolumeControl.svelte';
  import ZonesLabel from '$lib/zones/ZonesLabel.svelte';
  import ZoneVolume from '$lib/zones/ZoneVolume.svelte';
  import InputGrid from './InputGrid.svelte';
  import JoinButton from './JoinButton.svelte';
  import { playingTrack } from './details.svelte';
  import { now } from './now.svelte';
  import OrderButton from './OrderButton.svelte';
  import ResumeOffer from './ResumeOffer.svelte';
  import SleepDialog from './SleepDialog.svelte';
  import SaveStation from './SaveStation.svelte';
  import Transport from './Transport.svelte';
  import TunerButtons from './TunerButtons.svelte';
  import { reception, tunedTo } from './tuner';

  interface Props {
    onclose: () => void;
    /** Offered on phones, where the zones aren't on the screen. */
    openZones?: () => void;
  }

  let { onclose, openZones }: Props = $props();

  const { stream } = $derived(player);
  const queue = $derived(stream?.queue);
  const position = $derived(stream ? house.position(stream) : 0);
  /** The song that a drag of the position belongs to. */
  const song = $derived(
    stream ? [...selection.ids, stream.id, queue?.index, stream.now.title].join() : '',
  );
  let drag = $state.raw<{ song: string; position: number } | null>(null);
  /** Where the person drags the position to. */
  const seeking = $derived(drag?.song === song ? drag.position : null);
  let inputsOpen = $state(false);
  let sleepOpen = $state(false);
  let soundOpen = $state(false);

  const details = playingTrack();
  const track = $derived(details.current);
  /** Set while a station plays that a search found. */
  const foundId = $derived(isFound(stream?.now.stationId) ? stream.now.stationId : undefined);
  const stations = resource(
    async () => (foundId ? call(api.GET('/api/v1/stations')) : null),
    ['stations'],
  );
  const savedId = $derived(stations.data?.items.find((station) => station.foundId === foundId)?.id);
  const withSound = $derived(player.zones.filter((zone) => zone.soundVersion).map((zone) => zone.id));
  const album = $derived(stream?.now.album ?? '');
  const asleepIn = $derived(player.sleepAt ? (player.sleepAt - clock.now) / 1000 : null);
  const sleepLabel = $derived.by(() => {
    if (asleepIn === null) return 'Sleep timer';
    // The clock is only known to about a second.
    return player.sleepAfterSong && asleepIn < 2 ? 'Off after song' : `Off in ${length(asleepIn)}`;
  });

  $effect(() => {
    if (!selection.ids.length) onclose();
  });
</script>

{#snippet tool(icon: string, label: string, run: () => void, solid = false, on = false)}
  <button type="button" class={['tool', { on }]} onclick={run}>
    <Icon d={icon} size={24} stroke={2} {solid} />
    <span>{label}</span>
  </button>
{/snippet}

<Modal label="Player" {onclose} class="player-view">
  <header>
    <IconButton label="Close" icon={glyphs.down} onclick={onclose} />
    {#if openZones}
      <button type="button" class="target clip" onclick={openZones}><ZonesLabel {selection} /></button>
    {:else}
      <strong class="target clip"><Line text={selection.title} between=" + " /></strong>
    {/if}
  </header>

  <div class="body">
    <div class="art">
      <Cover src={now.item?.artUrl} name={now.item?.album || now.title} pixels={420} eager />
    </div>

    <div class="side">
      <div class="title">
        <div>
          <h2 dir="auto">{now.title}</h2>
          {#if now.problem}
            <p class="problem" role="alert"><Icon d={glyphs.warning} size={18} /> {now.problem}</p>
          {:else if stream?.now.kind === 'track'}
            <p dir="auto">
              {#if track?.artistId}<a href={`/artists/${track.artistId}`}>{now.detail}</a>{:else}{now.detail}{/if}
            </p>
            {#if album}
              <p dir="auto">
                {#if stream.now.albumId}<a href={`/albums/${stream.now.albumId}`}>{album}</a>{:else}{album}{/if}
              </p>
            {/if}
          {:else if now.detail}
            <p dir={direction(now.detail)}>{now.detail}</p>
          {/if}
          {#if track}<p class="quality">{quality(track)}</p>{/if}
          {#if stream?.tuner && !now.starting}
            {const tuned = $derived(tunedTo(stream.tuner))}
            <p class="quality">{facts(tuned !== now.title && tuned, reception(stream.tuner))}</p>
          {/if}
        </div>
        {#if track}<FavoriteButton {track} />{/if}
        {#if foundId && stations.data && !now.starting}
          <SaveStation name={now.title} {foundId} {savedId} />
        {/if}
      </div>

      {#if player.streams.length > 1}
        <ul class="streams">
          {#each player.streams as other (other.id)}
            <li>
              <button type="button" onclick={() => selection.set(other.zoneIds.filter((id) => selection.has(id)))}>
                <strong class="clip" dir="auto">{titleOf(other.now)}</strong>
                {const names = $derived(house.names(other.zoneIds.filter((id) => selection.has(id))))}
                <span dir={direction(names)}>{names}</span>
              </button>
            </li>
          {/each}
        </ul>
      {/if}

      {#if stream?.now.duration && stream.now.kind !== 'station' && !now.starting}
        {const total = $derived(stream.now.duration)}
        <div class="seek">
          <!-- Keyed, so that a drag ends with its song and doesn't move the next one. -->
          {#key song}
            <Slider
              label="Position"
              value={position}
              max={total}
              step={1}
              disabled={!stream.canSeek}
              valueText={spokenTime(seeking ?? position)}
              oninput={(value) => (drag = { song, position: value })}
              onchange={(value) => {
                drag = null;
                void actions.seek(value);
              }}
            />
          {/key}
          <span>{clockTime(seeking ?? position)}</span>
          <span>{clockTime(total)}</span>
        </div>
      {/if}

      <div class="controls">
        {#if stream}<OrderButton kind="shuffle" {stream} />{/if}
        <Transport large />
        {#if stream}<OrderButton kind="repeat" {stream} />{/if}
      </div>
      {#if stream?.tuner && !now.starting}<TunerButtons {stream} />{/if}

      <JoinButton />
      {#if player.resumable && player.streams.length}
        <ResumeOffer item={player.resumable} />
      {/if}

      <div class="tools">
        {#if queue}{@render tool(glyphs.queue, 'Queue', () => router.go('/queue'))}{/if}
        {#if stream?.tuner}{@render tool(glyphs.radio, 'Tuner', () => router.go('/radio/tuner'))}{/if}
        {@render tool(glyphs.inputs, 'Inputs', () => (inputsOpen = true))}
        {#if withSound.length}
          {@render tool(glyphs.sound, 'Sound', () => (soundOpen = true))}
        {/if}
        {@render tool(
          glyphs.sleep,
          sleepLabel,
          () => (sleepOpen = true),
          false,
          asleepIn !== null,
        )}
        {#if stream && player.movable && !now.starting}
          {@render tool(glyphs.move, 'Move', () => void actions.move(stream))}
        {/if}
        {#if player.streams.length}
          {@render tool(solids.stop, 'Stop', () => void actions.stop(), true)}
        {/if}
      </div>

      <div class="volumes">
        {#if player.zones.length > 1}
          <div class="all">
            <VolumeControl
              name={selection.title}
              zoneIds={selection.ids}
              mutable={player.mutable}
              volume={player.volume}
              muted={player.muted}
            />
          </div>
        {/if}
        <ul>
          {#each player.zones as zone (zone.id)}
            <li><span class="clip" dir={direction(house.name(zone.id))}>{house.name(zone.id)}</span><ZoneVolume {zone} /></li>
          {/each}
        </ul>
      </div>
    </div>
  </div>
  <ToastList {toasts} />

  <Sheet open={inputsOpen} title="Inputs" onclose={() => (inputsOpen = false)}>
    <InputGrid onplay={() => (inputsOpen = false)} />
  </Sheet>
  {#if soundOpen && withSound.length}
    <SoundSheet zoneIds={withSound} onclose={() => (soundOpen = false)} />
  {/if}
  {#if sleepOpen}<SleepDialog onclose={() => (sleepOpen = false)} />{/if}
</Modal>

<style>
  :global(dialog.player-view) {
    width: 100%;
    height: 100dvh;
    animation: rise 0.18s ease-out;
  }

  /* Modal's content fills the dialog, so the messages stay at the bottom. */
  :global(dialog.player-view > .content) {
    height: 100%;
    padding: 0 env(safe-area-inset-right) 0 env(safe-area-inset-left);
  }

  header {
    flex: none;
    display: flex;
    align-items: center;
    gap: 8px;
    padding: calc(8px + env(safe-area-inset-top)) 60px 8px 8px;
  }

  .target {
    flex: 1;
    min-height: var(--tap);
    border: 0;
    border-radius: 22px;
    background: none;
    line-height: var(--tap);
    font-weight: var(--bold);
    text-align: center;
  }

  /* Several names are a row of their own, which text-align doesn't move. */
  strong.target :global(.parts) {
    justify-content: center;
  }

  button.target {
    padding: 0 16px;
    background: var(--raised);
  }

  .body {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 18px;
    min-height: 0;
    padding: 4px 24px calc(24px + env(safe-area-inset-bottom));
    overflow-y: auto;
  }

  .art {
    flex: none;
    width: min(100%, 38dvh, 420px);
  }

  .side {
    display: flex;
    flex-direction: column;
    gap: 14px;
    width: 100%;
    max-width: 480px;
    container-type: inline-size;
  }

  .title {
    display: flex;
    align-items: flex-start;
    gap: 8px;
  }

  .title > div {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  h2 {
    font-size: 26px;
  }

  .title a {
    color: inherit;
    text-decoration-color: var(--line);
    text-underline-offset: 3px;
  }

  .title p {
    margin-top: 2px;
    line-height: 24px;
  }

  .quality {
    color: var(--muted);
    font-size: var(--size-s);
  }

  .problem {
    display: flex;
    gap: 6px;
    color: var(--danger);
  }

  .problem :global(svg) {
    flex: none;
    margin-top: 3px;
  }

  .seek {
    display: grid;
    grid-template-columns: 1fr auto;
    font-size: var(--size-s);
    font-variant-numeric: tabular-nums;
  }

  .seek :global(input) {
    grid-column: 1 / -1;
  }

  .seek span {
    margin-top: -8px;
  }

  .controls {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: clamp(4px, 3vw, 18px);
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .streams {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .streams button {
    width: 100%;
    min-height: 56px;
    padding: 6px 14px;
    border: 0;
    border-radius: 12px;
    background: var(--card);
    text-align: left;
    line-height: 1.3;
  }

  @media (hover: hover) {
    .streams button:hover {
      background: var(--raised);
    }
  }

  .streams strong,
  .streams span {
    display: block;
  }

  .streams span {
    color: var(--muted);
    font-size: var(--size-s);
  }

  .volumes {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin: 0 -12px;
  }

  /* As wide as the sliders below, which have a power button. */
  .all {
    display: flex;
    padding-right: 44px;
  }

  .volumes li + li {
    margin-top: 6px;
  }

  .volumes li > span {
    display: block;
    padding-left: 12px;
    font-size: var(--size-s);
    font-weight: var(--bold);
  }

  .tools {
    display: flex;
    gap: 6px;
  }

  /* Six or seven of them are too narrow for their names on a small phone. */
  @container (max-width: 380px) {
    .tools:has(.tool:nth-child(6)) {
      display: grid;
      grid-template-columns: repeat(3, 1fr);
    }

    .tools:has(.tool:nth-child(7)) {
      grid-template-columns: repeat(4, 1fr);
    }
  }

  .tool {
    flex: 1 1 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 4px;
    min-width: 0;
    min-height: 64px;
    padding: 6px 2px;
    border: 0;
    border-radius: 12px;
    background: var(--card);
    font-size: 13px;
    font-weight: var(--bold);
    line-height: 1.2;
  }

  @media (hover: hover) {
    .tool:hover {
      background: var(--raised);
    }
  }

  .tool.on {
    background: var(--accent);
    color: var(--on-accent);
    box-shadow: var(--chosen);
  }

  /* A phone held sideways is too low for the cover, which can't scroll here. */
  @media (min-width: 800px) and (min-height: 560px) {
    :global(dialog.player-view) {
      width: min(960px, 100% - 48px);
      height: min(720px, 100dvh - 48px);
      border: 1px solid var(--line);
      border-radius: var(--radius-l);
    }

    .body {
      flex-direction: row;
      align-items: flex-start;
      gap: 32px;
      padding: 8px 32px 32px;
      overflow: hidden;
    }

    .art {
      flex: 0 1 400px;
    }

    .side {
      flex: 1 1 400px;
      max-width: none;
      max-height: 100%;
      padding: 0 12px;
      overflow-y: auto;
    }
  }
</style>
