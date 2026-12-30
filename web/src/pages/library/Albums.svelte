<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { facts } from '$lib/format';
  import { paged } from '$lib/paged.svelte';
  import { cardText, cardWidth } from '$lib/ui/CardGrid.svelte';
  import AlbumCard from './AlbumCard.svelte';
  import LibraryEmpty from './LibraryEmpty.svelte';
  import LibraryTabs from './LibraryTabs.svelte';
  import LongList from './LongList.svelte';
  import SortPicker from './SortPicker.svelte';
  import { albumSort } from './sorts.svelte';

  const sort = $derived(albumSort.key);
  const list = $derived.by(() => {
    const by = sort;
    return paged(`albums/${by}`, (query) =>
      call(api.GET('/api/v1/library/albums', { params: { query: { ...query, sort: by } } })),
    );
  });
</script>

<LibraryTabs>
  {#if list.total !== 0}<SortPicker sort={albumSort} />{/if}
</LibraryTabs>
<LongList
  {list}
  letters={{ list: 'albums', sort }}
  label="Albums"
  rowHeight={cardText}
  minWidth={cardWidth}
  gap={16}
>
  {#snippet item(album)}
    {#if album}
      <AlbumCard {album} detail={sort === 'year' ? facts(album.year, album.artist) : album.artist} />
    {/if}
  {/snippet}
  {#snippet empty()}<LibraryEmpty />{/snippet}
</LongList>
