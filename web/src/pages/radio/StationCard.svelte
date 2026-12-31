<script lang="ts">
  // A saved station. A tap plays it.
  import type { Station } from '$lib/api/types';
  import { hearing, playStation } from '$lib/stations';
  import MediaCard from '$lib/ui/MediaCard.svelte';
  import type { MenuItem } from '$lib/ui/Menu.svelte';

  interface Props {
    station: Station;
    items?: MenuItem[];
  }

  let { station, items }: Props = $props();
  const stream = $derived(hearing(station));
</script>

<MediaCard
  title={station.name}
  detail={stream?.now.artist}
  art={station.artUrl}
  current={!!stream}
  onplay={() => void playStation(station)}
  menu={items}
/>
