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
  import { listOf } from './collections';
  import PlayButtons from './PlayButtons.svelte';

  let { params }: { params: Params } = $props();

  const id = $derived(params.id ?? '');
  const detail = resource(() =>
    call(api.GET('/api/v1/library/artists/{id}', { params: { path: { id } } })),
  );
  const albums = $derived(listOf(detail.data?.albums ?? []));
  const songs = $derived.by(() => {
    const path = { id };
    return paged(
      `artists/${id}/songs`,
      (query) => call(api.GET('/api/v1/library/artists/{id}/tracks', { params: { path, query } })),
      ['library', 'favorites'],
    );
  });
  // Guests have songs only.
  const showSongs = $derived(!detail.data?.albums.length || router.query.get('show') === 'songs');
</script>

<Loaded resource={detail} gone="This artist is gone">
  {#snippet children({ artist, albums: own })}
    <PageHeader
      title={artist.name}
      detail={facts(own.length > 0 && count(own.length, 'album'), count(artist.trackCount, 'song'))}
      back={{ label: 'Library', href: '/library/artists' }}
      cover={{ src: artist.artUrl, round: true }}
    >
      {#snippet actions()}
        <PlayButtons item={{ kind: 'artist', id: artist.id, title: artist.name }} />
      {/snippet}
    </PageHeader>
    {#if own.length}
      <Tabs
        label={artist.name}
        tabs={[
          { label: 'Albums', href: `/artists/${artist.id}` },
          { label: 'Songs', href: `/artists/${artist.id}?show=songs` },
        ]}
      />
    {/if}
    {#if showSongs}
      <VirtualList list={songs} label="Songs" rowHeight={songHeight}>
        {#snippet item(track)}
          <SongRow {track} detail={track?.album} context={{ kind: 'artist', id: artist.id }} />
        {/snippet}
      </VirtualList>
    {:else}
      <VirtualList list={albums} label="Albums" rowHeight={cardText} minWidth={cardWidth} gap={16}>
        {#snippet item(album)}
          {#if album}
            <AlbumCard {album} detail={facts(album.year, count(album.trackCount, 'song'))} />
          {/if}
        {/snippet}
      </VirtualList>
    {/if}
  {/snippet}
</Loaded>
