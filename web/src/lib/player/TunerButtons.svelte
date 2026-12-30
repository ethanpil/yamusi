<script lang="ts">
  // Moves the tuner by one step or to the next station, for the selected zones that hear it.
  import { actions } from '$lib/actions.svelte';
  import type { Stream } from '$lib/api/types';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';

  let { stream }: { stream: Stream } = $props();

  const back = 'M12 5l-7 7 7 7M19 5l-7 7 7 7';
  const ahead = 'M5 5l7 7-7 7M12 5l7 7-7 7';
  const searching = $derived(!!stream.tuner?.searching);
</script>

<div role="group" aria-label="Tune">
  <IconButton label="Search down" icon={back} onclick={() => actions.tune(stream, 'search_down')} />
  <IconButton label="Step down" icon={glyphs.back} onclick={() => actions.tune(stream, 'down')} />
  <!-- It keeps its place, so that the buttons beside it don't move under a finger. -->
  <span class={{ hidden: !searching }}>
    <IconButton label="Stop search" icon={glyphs.close} disabled={!searching} onclick={() => actions.tune(stream, 'stop')} />
  </span>
  <IconButton label="Step up" icon={glyphs.forward} onclick={() => actions.tune(stream, 'up')} />
  <IconButton label="Search up" icon={ahead} onclick={() => actions.tune(stream, 'search_up')} />
</div>

<style>
  div {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: clamp(4px, 2vw, 12px);
  }

  div :global(button.icon-button) {
    width: 48px;
    height: 48px;
    background: var(--raised);
  }

  @media (hover: hover) {
    div :global(button.icon-button:hover:enabled) {
      background: color-mix(in srgb, var(--raised) 80%, var(--text));
    }
  }

  span {
    display: flex;
  }

  .hidden {
    visibility: hidden;
  }
</style>
