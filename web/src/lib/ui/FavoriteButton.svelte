<script lang="ts">
  import { isolated } from '$lib/bidi';
  import { actions } from '$lib/actions.svelte';
  import type { Track } from '$lib/api/types';
  import { glyphs } from './glyphs';
  import IconButton from './IconButton.svelte';

  let { track }: { track: Track } = $props();
  const on = $derived(actions.isFavorite(track));
</script>

<span class={{ on }}>
  <IconButton
    label={`Favorite ${isolated(track.title)}`}
    aria-pressed={on}
    icon={glyphs.heart}
    size={20}
    onclick={() => actions.favorite(track, !on)}
  />
</span>

<style>
  span {
    flex: none;
    display: flex;
  }

  .on {
    color: var(--heart, var(--accent-text));
  }

  .on :global(svg) {
    fill: currentColor;
  }
</style>
