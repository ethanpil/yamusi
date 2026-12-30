<script lang="ts">
  // A saved announcement. A tap plays it.
  import type { Snippet } from 'svelte';
  import { actions } from '$lib/actions.svelte';
  import { preview } from '$lib/announce/preview.svelte';
  import PreviewButton from '$lib/announce/PreviewButton.svelte';
  import type { Announcement } from '$lib/api/types';
  import { clockTime } from '$lib/format';
  import { solids } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';

  /** The children are buttons at the end, such as a Menu. */
  let { announcement, children }: { announcement: Announcement; children?: Snippet } = $props();

  // Without the row, nothing on the screen stops it. The ID stays when the list loads again.
  const id = $derived(announcement.id);
  $effect(() => {
    const mine = id;
    return () => {
      if (preview.id === mine) preview.stop();
    };
  });
</script>

<div class="row">
  <button type="button" class="main" onclick={() => actions.announce(announcement)}>
    <span class="play"><Icon d={solids.play} size={20} solid /></span>
    <span class="text">
      <!-- Not part of the name, or it would decide the direction. -->
      <span class="visually-hidden">Play</span>
      <strong dir="auto">{announcement.name}</strong>
      <span class="muted">{clockTime(announcement.duration)}</span>
    </span>
  </button>
  <PreviewButton {announcement} />
  {@render children?.()}
</div>

<style>
  .row {
    display: flex;
    align-items: center;
    padding-right: 8px;
    border-radius: var(--radius);
    background: var(--card);
  }

  .main {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    min-height: 60px;
    padding: 8px 14px;
    border: 0;
    border-radius: var(--radius);
    background: none;
    text-align: left;
  }

  @media (hover: hover) {
    .main:hover {
      background: var(--raised);
    }
  }

  .play {
    flex: none;
    display: flex;
  }

  .text {
    flex: 1;
    min-width: 0;
    line-height: 1.3;
  }

  strong {
    display: block;
    font-size: 17px;
    overflow-wrap: anywhere;
  }

  .muted {
    font-size: var(--size-s);
    font-variant-numeric: tabular-nums;
  }
</style>
