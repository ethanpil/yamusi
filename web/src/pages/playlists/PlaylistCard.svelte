<script lang="ts">
  import type { Playlist } from '$lib/api/types';
  import { count } from '$lib/format';
  import MediaCard from '$lib/ui/MediaCard.svelte';
  import { play } from '../library/collections';

  let { playlist }: { playlist: Playlist } = $props();
  const { id, name, trackCount, artUrls } = $derived(playlist);
</script>

<MediaCard
  href={`/playlists/${id}`}
  title={name}
  detail={count(trackCount, 'song')}
  art={artUrls}
  onplay={trackCount ? () => play({ kind: 'playlist', id, title: name }) : undefined}
/>
