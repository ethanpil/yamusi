<script lang="ts" module>
  import { house } from '$lib/house.svelte';
  import { selection } from '$lib/selection.svelte';

  /** The loudest that the zones would use by themselves. */
  export function usualVolume(): number {
    const zones = selection.musicIds.length ? selection.musicIds : house.everywhere.zoneIds;
    return Math.max(1, ...zones.map((id) => house.zone(id)?.announceVolume ?? 1));
  }
</script>

<script lang="ts">
  // The volume of one announcement, for all zones.
  import Slider from '$lib/ui/Slider.svelte';

  let { volume = $bindable() }: { volume: number } = $props();
  const change = (value: number) => (volume = value);
</script>

<div>
  <Slider label="Announcement volume" min={1} value={volume} oninput={change} onchange={change} />
  <output>{volume}</output>
</div>

<style>
  div {
    display: flex;
    align-items: center;
  }

  output {
    width: 38px;
    text-align: right;
    font-size: var(--size-s);
    font-variant-numeric: tabular-nums;
  }
</style>
