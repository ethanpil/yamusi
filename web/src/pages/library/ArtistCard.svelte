<script lang="ts">
  import type { Artist } from '$lib/api/types';
  import { count } from '$lib/format';
  import MediaCard from '$lib/ui/MediaCard.svelte';
  import { play } from './collections';

  let { artist }: { artist: Artist } = $props();
</script>

<MediaCard
  href={`/artists/${artist.id}`}
  title={artist.name}
  detail={artist.albumCount ? count(artist.albumCount, 'album') : count(artist.trackCount, 'song')}
  art={artist.artUrl}
  round
  onplay={() => play({ kind: 'artist', id: artist.id, title: artist.name })}
/>
