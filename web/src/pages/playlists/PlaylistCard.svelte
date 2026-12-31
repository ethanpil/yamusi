<script lang="ts">
  import type { Playlist } from '$lib/api/types';
  import { count } from '$lib/format';
  import MediaCard from '$lib/ui/MediaCard.svelte';
  import { cardMenu, play } from '../library/collections';

  let { playlist }: { playlist: Playlist } = $props();
  const { id, name, trackCount, artUrls } = $derived(playlist);
  const item = $derived({ kind: 'playlist' as const, id, title: name });
</script>

<MediaCard
  href={`/playlists/${id}`}
  title={name}
  detail={count(trackCount, 'song')}
  art={artUrls}
  onplay={trackCount ? () => play(item) : undefined}
  menu={trackCount ? cardMenu(item) : undefined}
/>
