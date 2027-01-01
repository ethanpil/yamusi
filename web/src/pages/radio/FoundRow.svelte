<script lang="ts">
  // A station that the search found. A tap plays it, and + saves it.
  import Line from '$lib/ui/Line.svelte';
  import type { FoundStation } from '$lib/api/types';
  import { facts } from '$lib/format';
  import SaveStation from '$lib/player/SaveStation.svelte';
  import { hearing, playStation } from '$lib/stations';
  import Cover from '$lib/ui/Cover.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import { countryName } from './countries';

  interface Props {
    station: FoundStation;
    /** What it is saved as, if it is. */
    savedId?: string;
  }

  let { station, savedId }: Props = $props();

  const known = $derived({ ...station, savedId });
  const now = $derived(!!hearing(known));
  const detail = $derived(
    facts(
      countryName(station.countryCode),
      ...station.tags.slice(0, 3),
      station.codec,
      station.bitrate && `${station.bitrate} kbit/s`,
    ),
  );
</script>

<!-- As high as a song. -->
<div class={['row', { now }]}>
  <button type="button" aria-current={now || undefined} onclick={() => playStation(known)}>
    <span class="lead"><Cover src={station.artUrl} name={station.name} pixels={44} /></span>
    <span class="text">
      <strong class="clip" dir="auto">{station.name}</strong>
      <span class="detail"><Line text={detail} /></span>
    </span>
    {#if now}<Icon d={glyphs.volume} size={20} stroke={2.2} />{/if}
  </button>
  <SaveStation name={station.name} foundId={station.id} {savedId} />
</div>

<style>
  .row {
    display: flex;
    align-items: center;
    height: 60px;
    margin: 0 -8px;
    border-radius: 12px;
  }

  @media (hover: hover) {
    .row:hover {
      background: var(--card);
    }
  }

  button {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    height: 100%;
    padding: 0 8px;
    border: 0;
    border-radius: 12px;
    background: none;
    text-align: left;
  }

  button > :global(svg) {
    flex: none;
  }

  .now strong,
  .now button > :global(svg) {
    color: var(--accent-text);
  }

  .lead {
    flex: none;
    width: 44px;
  }

  .text {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-width: 0;
    line-height: 1.3;
  }

  .detail {
    color: var(--muted);
    font-size: var(--size-s);
  }
</style>
