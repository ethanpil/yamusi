<script lang="ts">
  import { api, call } from '$lib/api/client';
  import type { Station } from '$lib/api/types';
  import { automation } from '$lib/automation.svelte';
  import { resource } from '$lib/resource.svelte';
  import { router } from '$lib/router.svelte';
  import { deleteStation } from '$lib/stations';
  import Button from '$lib/ui/Button.svelte';
  import CardGrid from '$lib/ui/CardGrid.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import RadioTabs from './RadioTabs.svelte';
  import StationCard from './StationCard.svelte';
  import StationDialog from './StationDialog.svelte';
  import StationOrder from './StationOrder.svelte';

  const stations = resource(() => call(api.GET('/api/v1/stations')), ['stations']);
  /** What the dialog changes, or "new". */
  let editing = $state.raw<Station | 'new' | null>(null);
  let sorting = $state(false);
  const schedule = ({ id, name }: Station) =>
    automation.addSchedule({ item: { kind: 'station', id }, title: name });
</script>

{#snippet add()}
  <Button onclick={() => (editing = 'new')}>Add by address</Button>
{/snippet}

<RadioTabs tab="Radio" />
<Loaded resource={stations}>
  {#snippet children({ items })}
    {#if !items.length}
      <EmptyState text="No stations yet">
        <div class="buttons">
          <Button variant="primary" onclick={() => router.go('/radio/search')}>Find stations</Button>
          {@render add()}
        </div>
      </EmptyState>
    {:else}
      <div class="buttons">
        {#if !sorting}{@render add()}{/if}
        <!-- One button, so that keyboards stay on it. -->
        {#if sorting || items.length > 1}
          <Button variant={sorting ? 'primary' : undefined} onclick={() => (sorting = !sorting)}>
            {sorting ? 'Done' : 'Reorder'}
          </Button>
        {/if}
      </div>
      {#if sorting}
        <StationOrder {items} onfail={stations.load} />
      {:else}
        <CardGrid label="My stations">
          {#each items as station (station.id)}
            <li>
              <StationCard
                {station}
                items={[
                  { label: 'Edit', run: () => (editing = station) },
                  { label: 'Schedule', run: () => schedule(station) },
                  { label: 'Delete station', run: () => void deleteStation(station), danger: true },
                ]}
              />
            </li>
          {/each}
        </CardGrid>
      {/if}
    {/if}
  {/snippet}
</Loaded>

{#if editing}
  <StationDialog station={editing === 'new' ? undefined : editing} onclose={() => (editing = null)} />
{/if}

<style>
  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-bottom: 18px;
  }
</style>
