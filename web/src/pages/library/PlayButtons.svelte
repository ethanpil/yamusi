<script lang="ts">
  // For the top of the page of an album, artist, genre, or folder.
  import type { Playable } from '$lib/actions.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Menu from '$lib/ui/Menu.svelte';
  import { play, queueMenu, shuffle } from './collections';

  let { item }: { item: Playable } = $props();
</script>

<Button variant="primary" onclick={() => play(item)}>Play</Button>
<Button onclick={() => shuffle(item)}>Shuffle</Button>
<Menu label={`More for ${item.title}`} items={queueMenu(item)} />
