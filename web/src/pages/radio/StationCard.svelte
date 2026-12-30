<script lang="ts">
  // A saved station. A tap plays it.
  import { isolated } from '$lib/bidi';
  import type { Station } from '$lib/api/types';
  import { hearing, playStation } from '$lib/stations';
  import MediaCard from '$lib/ui/MediaCard.svelte';
  import Menu, { type MenuItem } from '$lib/ui/Menu.svelte';

  interface Props {
    station: Station;
    items?: MenuItem[];
  }

  let { station, items }: Props = $props();
  const stream = $derived(hearing(station));
</script>

{#snippet menu()}
  <Menu label={`More for ${isolated(station.name)}`} items={items ?? []} />
{/snippet}

<MediaCard
  title={station.name}
  detail={stream?.now.artist}
  art={station.artUrl}
  current={!!stream}
  onplay={() => void playStation(station)}
  end={items ? menu : undefined}
/>
