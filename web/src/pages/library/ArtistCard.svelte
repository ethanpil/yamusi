<script lang="ts">
  import type { Artist } from '$lib/api/types';
  import { count } from '$lib/format';
  import MediaCard from '$lib/ui/MediaCard.svelte';
  import { cardMenu, play } from './collections';

  let { artist }: { artist: Artist } = $props();
  const item = $derived({ kind: 'artist' as const, id: artist.id, title: artist.name });
</script>

<MediaCard
  href={`/artists/${artist.id}`}
  title={artist.name}
  detail={artist.albumCount ? count(artist.albumCount, 'album') : count(artist.trackCount, 'song')}
  art={artist.artUrl}
  round
  onplay={() => play(item)}
  menu={cardMenu(item)}
/>
