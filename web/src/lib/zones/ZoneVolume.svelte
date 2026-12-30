<script lang="ts">
  // Volume and power of one zone.
  import { isolated } from '$lib/bidi';
  import { actions } from '$lib/actions.svelte';
  import type { Zone } from '$lib/api/types';
  import { house } from '$lib/house.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';
  import VolumeControl from './VolumeControl.svelte';

  let { zone }: { zone: Zone } = $props();

  const online = $derived(house.online(zone.id));
  const name = $derived(house.name(zone.id));
  const on = $derived(online && zone.power);
  let switching = $state(false);

  async function flip() {
    if (switching) return;
    switching = true;
    await actions.power(!zone.power, [zone.id]);
    switching = false;
  }
</script>

<div>
  <VolumeControl
    {name}
    zoneIds={[zone.id]}
    mutable={on && zone.features.includes('mute') ? [zone.id] : []}
    volume={on && zone.features.includes('volume') ? zone.volume : null}
    muted={zone.muted}
  />
  <IconButton
    label={`Turn ${zone.power ? 'off' : 'on'} ${isolated(name)}`}
    icon={glyphs.power}
    size={20}
    disabled={!online}
    aria-busy={switching || undefined}
    onclick={flip}
  />
</div>

<style>
  div {
    display: flex;
    align-items: center;
  }
</style>
