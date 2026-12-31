<script lang="ts">
  import type { Album } from '$lib/api/types';
  import MediaCard from '$lib/ui/MediaCard.svelte';
  import { albumMenu, play } from './collections';

  interface Props {
    album: Album;
    /** The second line. The artist by default. */
    detail?: string;
  }

  let { album, detail = album.artist }: Props = $props();
</script>

<MediaCard
  href={`/albums/${album.id}`}
  title={album.title}
  {detail}
  art={album.artUrl}
  onplay={() => play({ kind: 'album', id: album.id, title: album.title })}
  menu={albumMenu(album)}
/>
