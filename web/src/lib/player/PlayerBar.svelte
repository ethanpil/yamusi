<script lang="ts">
  // The bar at the bottom. It is highlighted while zones are selected, because it controls them.
  import { tick } from 'svelte';
  import AnnounceButton from '$lib/announce/AnnounceButton.svelte';
  import { direction } from '$lib/bidi';
  import { clockTime, quality, separator, spokenTime } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { player } from '$lib/player.svelte';
  import { selection } from '$lib/selection.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Cover from '$lib/ui/Cover.svelte';
  import FavoriteButton from '$lib/ui/FavoriteButton.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import Line from '$lib/ui/Line.svelte';
  import VolumeControl from '$lib/zones/VolumeControl.svelte';
  import ZonesLabel from '$lib/zones/ZonesLabel.svelte';
  import { playingTrack } from './details.svelte';
  import JoinButton from './JoinButton.svelte';
  import { now } from './now.svelte';
  import QueueButton from './QueueButton.svelte';
  import Transport from './Transport.svelte';
  import { playerView } from './view.svelte';

  interface Props {
    /** On phones, the zones are in a sheet. */
    compact: boolean;
    openZones: () => void;
  }

  let { compact, openZones }: Props = $props();

  const { stream } = $derived(player);
  let none = $state<HTMLElement>();

  async function clear() {
    selection.clear();
    await tick();
    none?.focus(); // The button is gone, and keyboards go on from here.
  }
  const canAnnounce = $derived(house.everywhere.zoneIds.length > 0);
  const details = playingTrack();
  /** The length of what plays, or 0 if it has none. */
  const total = $derived(stream && stream.now.kind !== 'station' && !now.starting ? (stream.now.duration ?? 0) : 0);
  const position = $derived(stream ? house.position(stream) : 0);
  const queue = $derived(now.starting ? undefined : stream?.queue);
  const place = $derived(queue && `${queue.index + 1} of ${queue.length}`);
  const format = $derived(queue && details.current ? quality(details.current) : '');
  const shown = $derived([total && `${clockTime(position)} / ${clockTime(total)}`, place, format].filter(Boolean));
  /** The same to read aloud, without the time that has passed, because that changes all the time. */
  const spoken = $derived([total && spokenTime(total), place && `song ${place}`, format].filter(Boolean));
</script>

{#snippet heart()}
  <!-- Its room stays while the next song loads. -->
  {#if stream?.now.trackId && !now.starting}
    <span class="heart">{#if details.current}<FavoriteButton track={details.current} />{/if}</span>
  {/if}
{/snippet}

<div class={['bar', { compact, on: selection.ids.length }]}>
  {#if selection.ids.length}
    {#if total}
      <div class="played"><div style:width={`${(position / total) * 100}%`}></div></div>
    {/if}
    {#if !compact}
      <div class="target">
        <span>Controlling{selection.listed ? ` ${selection.listed} zones` : ''}</span>
        <strong dir={direction(selection.title)}>{selection.title}</strong>
      </div>
    {/if}
    <div class="now">
      <button type="button" class="open" aria-haspopup="dialog" onclick={() => (playerView.open = true)}>
        <span class="art"><Cover src={now.item?.artUrl} name={now.item?.album || now.title} pixels={52} eager /></span>
        <span class="text">
          <strong class="clip" dir="auto">{now.title}</strong>
          {#if now.problem}
            <span class="clip" title={now.problem}><Icon d={glyphs.warning} size={14} stroke={2.2} /> {now.problem}</span>
          {:else}
            <span class="detail"><Line text={now.longDetail} /></span>
          {/if}
          {#if shown.length}
            <span class="facts" aria-hidden="true">
              {#each shown as fact, i (i)}<span>{i ? separator : ''}{fact}</span>{/each}
            </span>
            <span class="visually-hidden">, {spoken.join(', ')}</span>
          {/if}
        </span>
        <span class="visually-hidden">, open player</span>
      </button>
      {#if !compact}{@render heart()}{/if}
      <Transport short={compact} />
      {#if !compact}<QueueButton />{/if}
    </div>
    <JoinButton />
    <div class="volume">
      <VolumeControl
        name={selection.title}
        zoneIds={selection.ids}
        mutable={player.mutable}
        volume={player.volume}
        muted={player.muted}
      />
    </div>
    {#if !compact}
      <Button variant="outline" onclick={clear}>Clear</Button>
    {/if}
  {:else if !compact}
    <strong bind:this={none} class="none" tabindex="-1">No zone selected</strong>
    <QueueButton />
  {/if}
  {#if compact}
    <div class="reach">
      <button type="button" class="zones clip" onclick={openZones}>
        {#if selection.ids.length}<ZonesLabel {selection} />{:else}Choose zones{/if}
      </button>
      {@render heart()}
      <QueueButton />
      {#if canAnnounce}<AnnounceButton />{/if}
    </div>
  {:else if canAnnounce}
    <AnnounceButton />
  {/if}
</div>

<style>
  .bar {
    position: relative;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end; /* What has no room in the first row stays below its usual place. */
    gap: 10px 24px;
    min-height: 84px;
    padding: 12px 24px max(12px, env(safe-area-inset-bottom));
    background: var(--raised);
  }

  .on {
    background: var(--accent);
    color: var(--on-accent);
    --slider: var(--on-accent);
    --rail: var(--accent-rail);
    --focus: var(--on-accent);
    --pressed: var(--on-accent);
    --on-pressed: var(--accent);
  }

  .played {
    position: absolute;
    top: 0;
    left: 0;
    width: 100%;
    height: 4px;
    background: color-mix(in srgb, var(--on-accent) 35%, var(--accent));
  }

  /* Never the color of the page above, or it looks like a gap in the bar. */
  .played div {
    height: 100%;
    background: var(--played);
  }

  .none {
    flex: 1;
    font-size: var(--size-l);
  }

  .target {
    flex: 1 1 200px;
    min-width: 0;
    font-size: var(--size-s);
  }

  .target strong {
    display: -webkit-box;
    overflow: hidden;
    font-size: var(--size-l);
    line-height: 1.15;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
  }

  .now {
    flex: 1.6 1 390px;
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .open {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    padding: 0;
    border: 0;
    border-radius: var(--radius-s);
    background: none;
    text-align: left;
  }

  .art {
    flex: none;
    width: 52px;
  }

  .text {
    display: flex;
    flex-direction: column;
    min-width: 0;
    line-height: 1.3;
  }

  .text span {
    font-size: var(--size-s);
  }

  /* One line. A fact without room goes to the next one, which nobody sees, so that no number loses its end. */
  .facts {
    display: flex;
    flex-wrap: wrap;
    height: 1.3em;
    overflow: hidden;
    white-space: pre;
    font-variant-numeric: tabular-nums;
  }

  .text :global(svg) {
    vertical-align: -2px;
  }

  .heart {
    flex: none;
    width: var(--tap);
    --heart: currentColor;
  }

  .volume {
    flex: 1 1 200px;
    display: flex;
    min-width: 0;
  }

  /* Leaves room for the song. */
  @media (max-width: 1199px) {
    .bar {
      column-gap: 14px;
    }

    .target {
      flex-basis: 150px;
    }

    .volume {
      flex-basis: 180px;
    }
  }

  .compact {
    justify-content: flex-start;
    gap: 6px 16px;
    min-height: 0;
    padding: 12px 14px max(14px, env(safe-area-inset-bottom));
  }

  .compact .now,
  .compact .volume {
    flex: 1 1 280px;
  }

  .compact .art {
    width: 48px;
  }

  /* Room for three lines, so that the page above doesn't move when a station or input has only two. */
  .compact .text {
    justify-content: center;
    min-height: calc(1.3 * (1rem + 2 * var(--size-s)));
  }

  .compact .volume {
    margin-left: -10px;
  }

  .reach {
    --tap: 48px; /* As high as the button for the zones. */
    flex: 1 0 100%;
    display: flex;
    gap: 10px;
    min-width: 0;
  }

  .zones {
    flex: 1;
    min-height: 48px;
    padding: 6px 18px;
    border: 0;
    border-radius: 24px;
    background: var(--bg);
    color: var(--text);
    font-weight: var(--bold);
  }
</style>
