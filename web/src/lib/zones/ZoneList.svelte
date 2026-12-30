<script lang="ts">
  // The one fixed list of zones: Everywhere, groups, then each receiver with its zones. It never
  // rearranges.
  import { actions } from '$lib/actions.svelte';
  import { automation } from '$lib/automation.svelte';
  import { house, sameZones, type Entry } from '$lib/house.svelte';
  import { selection as shared, type Selection } from '$lib/selection.svelte';
  import { router } from '$lib/router.svelte';
  import SoundSheet from '$lib/sound/SoundSheet.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import EntryDialog from './EntryDialog.svelte';
  import EntryRow from './EntryRow.svelte';
  import { steady } from './steady';
  import ZoneRow from './ZoneRow.svelte';

  interface Props {
    /** Choose zones without controlling them, as in the question where to play something. */
    choosing?: Selection;
    /** The only zones to offer, or null for all. */
    among?: string[] | null;
    /** Runs once people said yes to every zone. */
    onall?: () => void;
  }

  let { choosing, among = null, onall }: Props = $props();

  const selection = $derived(choosing ?? shared);
  const canSave = $derived(
    !choosing &&
      selection.musicIds.length > 1 &&
      ![house.everywhere, ...house.groupEntries, ...house.receiverEntries].some((entry) =>
        sameZones(entry.zoneIds, selection.musicIds),
      ),
  );
  const offers = (zoneId: string) => !among || among.includes(zoneId);
  const offersAll = (entry: Entry) => entry.zoneIds.every(offers);
  const receivers = $derived(
    among
      ? house.receiverEntries
          .map((entry) => ({ ...entry, zoneIds: entry.zoneIds.filter(offers) }))
          .filter((entry) => entry.zoneIds.length)
      : house.receiverEntries,
  );
  let editing = $state.raw<{ entry?: Entry; zoneIds?: string[] } | null>(null);
  let sounding = $state('');
  const edit = (entry: Entry) => (choosing ? undefined : () => (editing = { entry }));
</script>

{#if house.loaded && !house.receivers.length}
  <EmptyState text="No receivers yet">
    {#if !choosing}
      <Button variant="primary" onclick={() => router.go('/settings/receivers')}>Add receivers</Button>
    {/if}
  </EmptyState>
{/if}

<div {@attach steady}>
  <ul>
    {#if house.everywhere.zoneIds.length > 1 && offersAll(house.everywhere)}
      <li><EntryRow entry={house.everywhere} {selection} {onall} /></li>
    {/if}
    {#each house.groupEntries.filter(offersAll) as entry (entry.id)}
      <li><EntryRow {entry} {selection} onedit={edit(entry)} /></li>
    {/each}
    {#each receivers as entry (entry.id)}
      {const zones = $derived(house.receiver(entry.id)?.zones ?? [])}
      <li class="receiver">
        <EntryRow {entry} {selection} onedit={edit(entry)} />
        <ul class="zones" aria-label={entry.name}>
          {#each zones.filter((zone) => (!choosing || zone.music) && offers(zone.id)) as zone (zone.id)}
            <li>
              <ZoneRow
                {zone}
                {selection}
                volume={!choosing}
                onsound={choosing ? undefined : () => (sounding = zone.id)}
              />
            </li>
          {/each}
        </ul>
      </li>
    {/each}
  </ul>

  {#if !choosing && house.zones.length > 0}
    <!-- Always as high, and never gone, so that nothing below moves when someone selects a zone. -->
    <div class="saves">
      {#if canSave}
        <button type="button" class="save" onclick={() => (editing = { zoneIds: selection.musicIds })}>
          Save as group
        </button>
      {:else if house.everywhere.zoneIds.length > 1}
        <button type="button" class="quiet" onclick={() => (editing = {})}>New group</button>
      {/if}
      <button
        type="button"
        class={canSave ? 'save' : 'quiet'}
        disabled={!selection.ids.length}
        onclick={() => automation.captureScene(selection.ids)}
      >
        Save as scene
      </button>
    </div>
  {/if}
  {#if !choosing && house.zones.length > 0}
    <button
      type="button"
      class="quiet"
      disabled={!house.zones.some((zone) => zone.power && house.online(zone.id))}
      onclick={() => actions.allOff()}>Turn everything off</button
    >
  {/if}
</div>

{#if sounding}
  <SoundSheet zoneIds={[sounding]} onclose={() => (sounding = '')} />
{/if}
{#if editing}
  <EntryDialog {...editing} onclose={() => (editing = null)} />
{/if}

<style>
  ul {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .receiver {
    margin-top: 8px;
  }

  .zones {
    gap: 4px;
    margin-top: 4px;
  }

  .saves {
    display: flex;
    gap: 8px;
    margin-top: 12px;
  }

  .save,
  .quiet {
    width: 100%;
    min-height: 48px;
    border-radius: var(--radius);
    background: none;
    font-weight: var(--bold);
  }

  .save {
    border: 1.5px dashed var(--accent);
  }

  .quiet {
    border: 1.5px solid transparent;
  }

  .saves + .quiet {
    margin-top: 4px;
  }

  @media (hover: hover) {
    .quiet:hover:enabled {
      background: var(--card);
    }
  }

  .quiet:disabled {
    opacity: 0.5;
  }
</style>
