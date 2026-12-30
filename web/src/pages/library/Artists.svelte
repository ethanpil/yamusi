<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { paged } from '$lib/paged.svelte';
  import { cardText, cardWidth } from '$lib/ui/CardGrid.svelte';
  import ArtistCard from './ArtistCard.svelte';
  import LibraryEmpty from './LibraryEmpty.svelte';
  import LibraryTabs from './LibraryTabs.svelte';
  import LongList from './LongList.svelte';

  const list = paged('artists', (query) =>
    call(api.GET('/api/v1/library/artists', { params: { query } })),
  );
</script>

<LibraryTabs />
<LongList
  {list}
  letters={{ list: 'artists', sort: 'title' }}
  label="Artists"
  rowHeight={cardText}
  minWidth={cardWidth}
  gap={16}
>
  {#snippet item(artist)}{#if artist}<ArtistCard {artist} />{/if}{/snippet}
  {#snippet empty()}<LibraryEmpty />{/snippet}
</LongList>
