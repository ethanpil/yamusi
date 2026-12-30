<script lang="ts">
  // The FM, AM, or DAB radio inside a receiver.
  import { isolated } from '$lib/bidi';
  import { api, call } from '$lib/api/client';
  import { house } from '$lib/house.svelte';
  import { playedBy } from '$lib/player/presets';
  import { resource } from '$lib/resource.svelte';
  import { router } from '$lib/router.svelte';
  import { selection } from '$lib/selection.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import Select from '$lib/ui/Select.svelte';
  import RadioTabs from './RadioTabs.svelte';
  import TunerView from './TunerView.svelte';
  import { tunersOf } from './tuners';

  const own = $derived(tunersOf(house.receivers, selection.ids));
  /** The one that the selected zones hear, which can be in another receiver that they follow. */
  const heard = $derived(
    house.receivers.find(({ id }) =>
      playedBy(id, 'tuner')?.zoneIds.some((zoneId) => selection.has(zoneId)),
    ),
  );
  const tuners = $derived(heard && !own.includes(heard) ? [heard, ...own] : own);
  const asked = $derived(router.query.get('receiver'));
  const receiver = $derived(tuners.find(({ id }) => id === asked) ?? heard ?? tuners[0]);
  const id = $derived(receiver?.online ? receiver.id : '');
  const tuner = resource(
    async () => (id ? call(api.GET('/api/v1/receivers/{id}/tuner', { params: { path: { id } } })) : null),
    ['presets'],
  );

  function choose(id: string) {
    router.go(`/radio/tuner?receiver=${encodeURIComponent(id)}`, { replace: true });
  }
</script>

<RadioTabs tab="Tuner" />
{#if receiver && tuners.length > 1}
  <div>
    <Select
      label="Receiver"
      value={receiver.id}
      options={tuners.map(({ id, name }) => ({ value: id, label: name }))}
      onchange={choose}
    />
  </div>
{/if}
{#if receiver && !receiver.online}
  <EmptyState text={`${isolated(receiver.name)} is offline`} />
{:else if receiver}
  <Loaded resource={tuner}>
    {#snippet children(tuner)}
      {#if tuner}
        {#key receiver.id}<TunerView receiverId={receiver.id} {tuner} />{/key}
      {/if}
    {/snippet}
  </Loaded>
{:else if house.loaded}
  <EmptyState text="No tuner in these zones" />
{/if}

<style>
  div {
    margin-bottom: 14px;
  }
</style>
