<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { count } from '$lib/format';
  import { paged } from '$lib/paged.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { songHeight } from '$lib/ui/SongRow.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import CollectionRow from './CollectionRow.svelte';
  import LibraryTabs from './LibraryTabs.svelte';

  const list = paged('genres', (query) =>
    call(api.GET('/api/v1/library/genres', { params: { query } })),
  );
</script>

<LibraryTabs />
<VirtualList {list} label="Genres" rowHeight={songHeight}>
  {#snippet item(genre)}
    {#if genre}
      <CollectionRow
        item={{ kind: 'genre', id: genre.id, title: genre.name }}
        href={`/genres/${genre.id}`}
        detail={count(genre.trackCount, 'song')}
      />
    {/if}
  {/snippet}
  {#snippet empty()}<EmptyState text="No genres yet" />{/snippet}
</VirtualList>
