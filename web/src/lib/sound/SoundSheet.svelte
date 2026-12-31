<script lang="ts">
  // The sound settings of a zone, or of one of several zones.
  import { isolated } from '$lib/bidi';
  import { house } from '$lib/house.svelte';
  import { actions } from '$lib/actions.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import Select from '$lib/ui/Select.svelte';
  import Sheet from '$lib/ui/Sheet.svelte';
  import SoundControls from './SoundControls.svelte';

  interface Props {
    /** Zones with sound settings. */
    zoneIds: string[];
    onclose: () => void;
  }

  let { zoneIds, onclose }: Props = $props();

  let chosen = $state('');
  const zone = $derived(house.zone(zoneIds.includes(chosen) ? chosen : (zoneIds[0] ?? '')));
  const online = $derived(!!zone && house.online(zone.id));
</script>

<Sheet
  open
  title="Sound"
  hint={zone && zoneIds.length === 1 ? house.name(zone.id) : undefined}
  tall
  {onclose}
>
  {#if zone}
    {#if zoneIds.length > 1}
      <div class="zone">
        <Select
          label="Zone"
          value={zone.id}
          options={zoneIds.map((id) => ({ value: id, label: house.name(id) }))}
          onchange={(id) => (chosen = id)}
        />
      </div>
    {/if}
    {#if !online}
      <EmptyState text="Offline" />
    {:else}
      {#if !zone.power}
        <Button variant="primary" onclick={() => actions.power(true, [zone.id])}>
          Turn on {isolated(house.name(zone.id))}
        </Button>
      {/if}
      <!-- Another zone starts over, so that no change goes to the wrong one. -->
      {#key zone.id}<SoundControls zoneId={zone.id} version={zone.soundVersion} />{/key}
    {/if}
  {/if}
</Sheet>

<style>
  .zone {
    margin-bottom: 14px;
  }
</style>
