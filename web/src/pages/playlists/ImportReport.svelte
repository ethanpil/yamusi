<script lang="ts">
  // What an import couldn't put into the playlist.
  import type { PlaylistImport } from '$lib/api/types';
  import { isolatedPath } from '$lib/bidi';
  import { count } from '$lib/format';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';

  interface Props {
    found: PlaylistImport;
    onopen: () => void;
    onclose: () => void;
  }

  let { found, onopen, onclose }: Props = $props();

  const title = $derived(
    found.playlist ? `${count(found.found, 'song')} imported` : 'No songs found',
  );
  const parts = $derived(
    [
      { name: 'Not found', entries: found.notFound, total: found.notFoundTotal },
      { name: 'Stations left out', entries: found.stations, total: found.stationsTotal },
    ].filter((part) => part.total),
  );
</script>

<Dialog open {title} {onclose}>
  {#each parts as { name, entries, total } (name)}
    <h3>{name} ({total.toLocaleString('en-US')})</h3>
    <ul aria-label={name}>
      {#each entries as entry (entry.line)}
        <li>
          {#if entry.title}<strong dir="auto">{entry.title}</strong>{/if}
          <span class={{ muted: entry.title }}>{isolatedPath(entry.location)}</span>
        </li>
      {/each}
      {#if total > entries.length}
        <li>{(total - entries.length).toLocaleString('en-US')} more</li>
      {/if}
    </ul>
  {/each}
  {#snippet actions()}
    {#if found.playlist}
      <Button variant="primary" onclick={onopen}>Open playlist</Button>
    {/if}
    <Button variant="plain" onclick={onclose}>Close</Button>
  {/snippet}
</Dialog>

<style>
  h3 {
    margin: 6px 0;
    font-size: 16px;
  }

  ul {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin: 0 0 14px;
    padding: 0;
    list-style: none;
    overflow-wrap: anywhere;
    line-height: 1.3;
  }

  strong {
    display: block;
  }

  .muted {
    font-size: var(--size-s);
  }
</style>
