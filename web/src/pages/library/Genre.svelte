<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { count, facts } from '$lib/format';
  import { paged } from '$lib/paged.svelte';
  import { resource } from '$lib/resource.svelte';
  import { router, type Params } from '$lib/router.svelte';
  import { cardText, cardWidth } from '$lib/ui/CardGrid.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import SongRow, { songHeight } from '$lib/ui/SongRow.svelte';
  import Tabs from '$lib/ui/Tabs.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import AlbumCard from './AlbumCard.svelte';
  import PlayButtons from './PlayButtons.svelte';

  let { params }: { params: Params } = $props();

  const id = $derived(params.id ?? '');
  const detail = resource(() =>
    call(api.GET('/api/v1/library/genres/{id}', { params: { path: { id } } })),
  );
  const albums = $derived.by(() => {
    const path = { id };
    return paged(`genres/${id}/albums`, (query) =>
      call(
        api.GET('/api/v1/library/genres/{id}/albums', {
          params: { path, query: { ...query, sort: 'artist' } },
        }),
      ),
    );
  });
  const songs = $derived.by(() => {
    const path = { id };
    return paged(
      `genres/${id}/songs`,
      (query) => call(api.GET('/api/v1/library/genres/{id}/tracks', { params: { path, query } })),
      ['library', 'favorites'],
    );
  });
</script>

<Loaded resource={detail} gone="This genre is gone">
  {#snippet children(genre)}
    <PageHeader
      title={genre.name}
      detail={count(genre.trackCount, 'song')}
      back={{ label: 'Library', href: '/library/genres' }}
    >
      {#snippet actions()}
        <PlayButtons item={{ kind: 'genre', id: genre.id, title: genre.name }} />
      {/snippet}
    </PageHeader>
    <Tabs
      label={genre.name}
      tabs={[
        { label: 'Albums', href: `/genres/${genre.id}` },
        { label: 'Songs', href: `/genres/${genre.id}?show=songs` },
      ]}
    />
    {#if router.query.get('show') === 'songs'}
      <VirtualList list={songs} label="Songs" rowHeight={songHeight}>
        {#snippet item(track)}
          <SongRow
            {track}
            detail={track && facts(track.artist, track.album)}
            context={{ kind: 'genre', id: genre.id }}
          />
        {/snippet}
      </VirtualList>
    {:else}
      <VirtualList list={albums} label="Albums" rowHeight={cardText} minWidth={cardWidth} gap={16}>
        {#snippet item(album)}{#if album}<AlbumCard {album} />{/if}{/snippet}
      </VirtualList>
    {/if}
  {/snippet}
</Loaded>
