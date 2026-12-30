<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { count, facts } from '$lib/format';
  import { paged } from '$lib/paged.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import SongRow, { songHeight } from '$lib/ui/SongRow.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import { favorites } from '../library/collections';
  import PlayButtons from '../library/PlayButtons.svelte';

  const list = paged(
    'favorites',
    (query) => call(api.GET('/api/v1/library/favorites', { params: { query } })),
    ['library', 'favorites'],
  );
</script>

{#snippet buttons()}<PlayButtons item={favorites} />{/snippet}

<PageHeader
  title="Favorites"
  detail={list.total ? count(list.total, 'song') : undefined}
  actions={list.total ? buttons : undefined}
/>
<VirtualList {list} label="Favorites" rowHeight={songHeight}>
  {#snippet item(track)}
    <SongRow {track} detail={track && facts(track.artist, track.album)} context={favorites} />
  {/snippet}
  {#snippet empty()}<EmptyState text="No favorites yet" />{/snippet}
</VirtualList>
