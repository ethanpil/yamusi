<script lang="ts">
  import { actions } from '$lib/actions.svelte';
  import { announcer } from '$lib/announce/announcer.svelte';
  import { preview } from '$lib/announce/preview.svelte';
  import PreviewButton from '$lib/announce/PreviewButton.svelte';
  import { api, call } from '$lib/api/client';
  import type { Announcement } from '$lib/api/types';
  import { isolated } from '$lib/bidi';
  import { clockTime } from '$lib/format';
  import { questions } from '$lib/questions.svelte';
  import { resource } from '$lib/resource.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { solids } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import Menu from '$lib/ui/Menu.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import FileButton from './FileButton.svelte';
  import NameDialog from './NameDialog.svelte';
  import VolumeDialog from './VolumeDialog.svelte';

  const saved = resource(() => call(api.GET('/api/v1/announcements')), ['announcements']);
  let renaming = $state.raw<Announcement | null>(null);
  let louder = $state.raw<Announcement | null>(null);

  $effect(() => () => preview.stop());

  async function rename({ id }: Announcement, name: string) {
    const params = { path: { id } };
    await call(api.PATCH('/api/v1/announcements/{id}', { params, body: { name } }));
    await saved.load();
  }

  async function remove({ id, name = '' }: Announcement) {
    const answer = await questions.ask({
      title: `Delete ${isolated(name)}?`,
      body: "This can't be undone.",
      options: [{ id: 'delete', label: 'Delete announcement' }],
    });
    if (!answer) return;
    if (preview.id === id) preview.stop();
    try {
      await call(api.DELETE('/api/v1/announcements/{id}', { params: { path: { id } } }));
      toasts.show(`${isolated(name)} deleted`);
    } catch (error) {
      toasts.error(error);
    }
    await saved.load();
  }
</script>

<PageHeader title="Announcements">
  {#snippet actions()}
    <Button variant="primary" onclick={() => announcer.record({ quick: false })}>Record</Button>
    <FileButton />
  {/snippet}
</PageHeader>

<Loaded resource={saved}>
  {#snippet children({ items })}
    {#if items.length}
      <ul aria-label="Announcements">
        {#each items as item (item.id)}
          <li>
            <button type="button" class="main" onclick={() => actions.announce(item)}>
              <span class="play"><Icon d={solids.play} size={20} solid /></span>
              <span class="text">
                <!-- Not part of the name, or it would decide the direction. -->
                <span class="visually-hidden">Play</span>
                <strong dir="auto">{item.name}</strong>
                <span class="muted">{clockTime(item.duration)}</span>
              </span>
            </button>
            <PreviewButton announcement={item} />
            <Menu
              label={`More for ${isolated(item.name ?? '')}`}
              items={[
                { label: 'Choose volume', run: () => (louder = item) },
                { label: 'Rename', run: () => (renaming = item) },
                { label: 'Delete announcement', run: () => void remove(item), danger: true },
              ]}
            />
          </li>
        {/each}
      </ul>
    {:else}
      <EmptyState text="No announcements yet" />
    {/if}
  {/snippet}
</Loaded>

{#if renaming}
  {const item = $derived(renaming)}
  <NameDialog
    title="Rename announcement"
    value={item.name}
    action="Save name"
    onsave={(name) => rename(item, name)}
    onclose={() => (renaming = null)}
  />
{:else if louder}
  <VolumeDialog announcement={louder} onclose={() => (louder = null)} />
{/if}

<style>
  ul {
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 720px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    align-items: center;
    padding-right: 8px;
    border-radius: var(--radius);
    background: var(--card);
  }

  .main {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    min-height: 60px;
    padding: 8px 14px;
    border: 0;
    border-radius: var(--radius);
    background: none;
    text-align: left;
  }

  @media (hover: hover) {
    .main:hover {
      background: var(--raised);
    }
  }

  .play {
    flex: none;
    display: flex;
  }

  .text {
    flex: 1;
    min-width: 0;
    line-height: 1.3;
  }

  strong {
    display: block;
    font-size: 17px;
    overflow-wrap: anywhere;
  }

  .muted {
    font-size: var(--size-s);
    font-variant-numeric: tabular-nums;
  }
</style>
