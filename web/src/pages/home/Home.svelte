<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { facts } from '$lib/format';
  import Notices from '$lib/player/Notices.svelte';
  import { newest } from '$lib/playlists.svelte';
  import { resource } from '$lib/resource.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import SongRow from '$lib/ui/SongRow.svelte';
  import AlbumCard from '../library/AlbumCard.svelte';
  import { allSongs, favorites, shuffle } from '../library/collections';
  import LibraryEmpty from '../library/LibraryEmpty.svelte';
  import Shelf from '../library/Shelf.svelte';
  import PlaylistCard from '../playlists/PlaylistCard.svelte';
  import SceneTiles from '../scenes/SceneTiles.svelte';

  const query = (limit: number) => ({ params: { query: { limit } } });
  const recent = resource(() => call(api.GET('/api/v1/library/recent', query(20))));
  const songs = resource(() => call(api.GET('/api/v1/library/tracks', query(1))));
  const loved = resource(
    () => call(api.GET('/api/v1/library/favorites', query(6))),
    ['library', 'favorites'],
  );
  const all = resource(() => call(api.GET('/api/v1/playlists')), ['playlists', 'library']);

  const maxCards = 20;
  /** The automatic ones that this page doesn't show already. */
  const heard = ['recently-played', 'most-played'];
  const lists = $derived.by(() => {
    const items = all.data?.items.filter((playlist) => playlist.trackCount) ?? [];
    return [
      ...items.filter((playlist) => heard.includes(playlist.id)),
      ...items.filter((playlist) => !playlist.automatic).sort(newest),
    ].slice(0, maxCards);
  });
</script>

{#snippet buttons()}
  <Button variant="primary" onclick={() => shuffle(allSongs)}>Shuffle all songs</Button>
  {#if loved.data?.total}
    <Button onclick={() => shuffle(favorites)}>Shuffle favorites</Button>
  {/if}
{/snippet}

<PageHeader title="Home" actions={songs.data?.total ? buttons : undefined} />
<Notices />
<SceneTiles />

{#if recent.data?.items.length}
  <Shelf title="Recently added" href="/library/albums?sort=added">
    {#each recent.data.items as album (album.id)}<li><AlbumCard {album} /></li>{/each}
  </Shelf>
{/if}
{#if lists.length}
  <Shelf title="Playlists" href="/playlists">
    {#each lists as playlist (playlist.id)}<li><PlaylistCard {playlist} /></li>{/each}
  </Shelf>
{/if}
{#if songs.data?.total === 0}
  <LibraryEmpty />
{:else if songs.problem && !songs.data}
  <EmptyState text={songs.problem.message}>
    <Button onclick={songs.load}>Try again</Button>
  </EmptyState>
{/if}
{#if loved.data?.items.length}
  <h2><a href="/playlists/favorites">Favorites</a></h2>
  <ul aria-label="Favorites">
    {#each loved.data.items as track (track.id)}
      <li><SongRow {track} detail={facts(track.artist, track.album)} context={favorites} /></li>
    {/each}
  </ul>
{/if}

<style>
  h2 a {
    display: inline-flex;
    align-items: center;
    min-height: var(--tap);
    color: inherit;
    text-decoration: none;
  }

  @media (hover: hover) {
    h2 a:hover {
      text-decoration: underline;
    }
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }
</style>
