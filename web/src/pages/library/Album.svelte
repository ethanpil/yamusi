<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { count, facts, length } from '$lib/format';
  import { resource } from '$lib/resource.svelte';
  import type { Params } from '$lib/router.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import SongRow from '$lib/ui/SongRow.svelte';
  import { commonQuality, discs } from './discs';
  import PlayButtons from './PlayButtons.svelte';

  let { params }: { params: Params } = $props();

  const detail = resource(
    () => call(api.GET('/api/v1/library/albums/{id}', { params: { path: { id: params.id ?? '' } } })),
    ['library', 'favorites'],
  );
  const parts = $derived(discs(detail.data?.tracks ?? []));
</script>

<Loaded resource={detail} gone="This album is gone">
  {#snippet children({ album, tracks })}
    <PageHeader
      title={album.title}
      detail={facts(
        album.year,
        count(tracks.length, 'song'),
        tracks.length > 0 && length(album.duration),
        commonQuality(tracks),
      )}
      back={{ label: 'Library', href: '/library/albums' }}
      cover={{ src: album.artUrl }}
    >
      {#snippet byline()}
        {#if album.artistId}<a class="artist" href={`/artists/${album.artistId}`}>{album.artist}</a>{:else}{album.artist}{/if}
      {/snippet}
      {#snippet actions()}
        {#if tracks.length}
          <PlayButtons item={{ kind: 'album', id: album.id, title: album.title }} />
        {/if}
      {/snippet}
    </PageHeader>
    {#each parts as disc, i (i)}
      {#if parts.length > 1}<h2>{disc.number ? `Disc ${disc.number}` : 'Other songs'}</h2>{/if}
      <ul aria-label={parts.length > 1 && disc.number ? `Disc ${disc.number}` : 'Songs'}>
        {#each disc.tracks as track (track.id)}
          <li>
            <SongRow
              {track}
              number={track.number || ''}
              detail={track.artist === album.artist ? '' : track.artist}
            />
          </li>
        {/each}
      </ul>
    {:else}
      <EmptyState text="Files not found" />
    {/each}
  {/snippet}
</Loaded>

<style>
  /* Easy to tap, without moving the text around it. */
  .artist {
    display: inline-block;
    margin: -12px 0;
    padding: 12px 0;
  }

  h2 {
    margin: 22px 0 6px;
    font-size: var(--size-l);
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }
</style>
