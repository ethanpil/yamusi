<script lang="ts">
  // For the top of the page of an album, artist, genre, folder, or playlist.
  import { isolated } from '$lib/bidi';
  import type { Playable } from '$lib/actions.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Menu, { type MenuItem } from '$lib/ui/Menu.svelte';
  import { itemMenu, play, shuffle } from './collections';

  interface Props {
    item: Playable;
    /** More entries for the menu, below the usual ones. */
    more?: MenuItem[];
  }

  let { item, more = [] }: Props = $props();
</script>

<Button variant="primary" onclick={() => play(item)}>Play</Button>
<Button onclick={() => shuffle(item)}>Shuffle</Button>
<Menu label={`More for ${isolated(item.title)}`} items={[...itemMenu(item), ...more]} />
