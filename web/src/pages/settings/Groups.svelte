<script lang="ts">
  import { isolated } from '$lib/bidi';
  import type { Group, IconName } from '$lib/api/types';
  import { house, type Entry } from '$lib/house.svelte';
  import { iconPath } from '$lib/icons';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import EntryDialog from '$lib/zones/EntryDialog.svelte';
  import Row from './Row.svelte';
  import Section from './Section.svelte';

  let editing = $state.raw<{ entry?: Entry } | null>(null);

  // Not from house.groupEntries, which leaves out groups whose receivers haven't answered yet.
  const entryOf = ({ id, name, icon, zoneIds }: Group): Entry => ({
    kind: 'group',
    id,
    name,
    icon: icon as IconName,
    zoneIds: house.music(zoneIds),
  });
</script>

<PageHeader title="Groups" back={{ label: 'Settings', href: '/settings' }}>
  {#snippet actions()}
    <Button variant="primary" disabled={!house.zones.length} onclick={() => (editing = {})}>
      New group
    </Button>
  {/snippet}
</PageHeader>

<Section>
  {#each house.groups as group (group.id)}
    <Row
      icon={iconPath(group.icon)}
      title={group.name}
      detail={isolated(house.names(group.zoneIds))}
      onclick={() => (editing = { entry: entryOf(group) })}
    />
  {:else}
    {#if house.loaded}<EmptyState text="No groups yet" />{/if}
  {/each}
</Section>

{#if editing}<EntryDialog {...editing} onclose={() => (editing = null)} />{/if}
