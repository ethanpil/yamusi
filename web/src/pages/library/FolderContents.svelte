<script lang="ts">
  // The folders in a folder, and then its songs, as in a file manager.
  import { api, call } from '$lib/api/client';
  import { facts } from '$lib/format';
  import { paged } from '$lib/paged.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import SongRow, { songHeight } from '$lib/ui/SongRow.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import FolderRow from './FolderRow.svelte';

  let { id }: { id: string } = $props();

  const folders = $derived.by(() => {
    const path = { id };
    return paged(`folders/${id}/folders`, (query) =>
      call(api.GET('/api/v1/library/folders/{id}/folders', { params: { path, query } })),
    );
  });
  const songs = $derived.by(() => {
    const path = { id };
    return paged(
      `folders/${id}/songs`,
      (query) => call(api.GET('/api/v1/library/folders/{id}/tracks', { params: { path, query } })),
      ['library', 'favorites'],
    );
  });
</script>

<VirtualList list={folders} label="Folders" rowHeight={songHeight}>
  {#snippet item(folder)}{#if folder}<FolderRow {folder} />{/if}{/snippet}
</VirtualList>
<VirtualList list={songs} label="Songs" rowHeight={songHeight}>
  {#snippet item(track)}
    <SongRow
      {track}
      detail={track && facts(track.artist, track.album)}
      context={{ kind: 'folder', id }}
    />
  {/snippet}
  {#snippet empty()}{#if folders.total === 0}<EmptyState text="No songs here" />{/if}{/snippet}
</VirtualList>
