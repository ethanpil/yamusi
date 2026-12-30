<script lang="ts">
  // A song with a handle to drag it. SortableSongs decides what happens.
  import { isolated } from '$lib/bidi';
  import type { Track } from '$lib/api/types';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import IconButton from '$lib/ui/IconButton.svelte';
  import type { MenuItem } from '$lib/ui/Menu.svelte';
  import SongRow from '$lib/ui/SongRow.svelte';

  interface Props {
    /** Undefined while it loads. */
    track: Track | undefined;
    at: number;
    /** The ID of the text that explains the handle. */
    hint: string;
    detail?: string;
    menu: MenuItem[];
    /** The song that a queue plays. Undefined outside of queues. */
    current?: boolean;
    /** It's above the current song. */
    played: boolean;
    /** How many pixels it makes room for the song that someone drags. */
    offset: number;
    /** Someone drags it, so its place is empty. */
    lifted: boolean;
    onplay: () => void;
    onremove: () => void;
    ongrip: (event: PointerEvent) => void;
    onkey: (event: KeyboardEvent) => void;
  }

  let {
    track,
    at,
    hint,
    detail,
    menu,
    current,
    played,
    offset,
    lifted,
    onplay,
    onremove,
    ongrip,
    onkey,
  }: Props = $props();

  const title = $derived(track?.title ?? '');
</script>

<div
  class={['row', { current, played, lifted }]}
  data-row={at}
  style:transform={offset ? `translateY(${offset}px)` : null}
>
  <div class="song"><SongRow {track} {detail} {current} {onplay} first={menu} /></div>
  {#if track}
    <span class={['remove', { hidden: current }]}>
      <IconButton
        label={`Remove ${isolated(title)}`}
        icon={glyphs.close}
        size={18}
        disabled={current}
        onclick={onremove}
      />
    </span>
    <button
      type="button"
      class="grip"
      data-grip
      aria-label={`Move ${isolated(title)}`}
      aria-describedby={hint}
      title="Drag, or press ↑ or ↓"
      onpointerdown={ongrip}
      onkeydown={onkey}
    >
      <Icon d={glyphs.grip} size={22} stroke={2.2} />
    </button>
  {/if}
</div>

<style>
  .row {
    display: flex;
    align-items: center;
    height: 60px;
    margin: 0 -8px; /* So that covers line up with the page. */
    border-radius: 12px;
  }

  /* The rows only glide while someone drags. When the row drops, everything is in place at once. */
  :global(.dragging) .row {
    transition: transform 0.15s ease-out;
  }

  .song {
    flex: 1;
    min-width: 0;
    padding: 0 8px;
  }

  .current {
    background: var(--card);
  }

  .played :global(strong) {
    color: var(--muted);
    font-weight: 600;
  }

  .lifted {
    visibility: hidden;
  }

  .remove {
    display: flex;
  }

  .hidden {
    visibility: hidden;
  }

  .grip {
    flex: none;
    display: grid;
    place-items: center;
    width: var(--tap);
    height: var(--tap);
    padding: 0;
    border: 0;
    border-radius: 50%;
    color: var(--muted);
    background: none;
    cursor: grab;
    touch-action: none; /* A finger drags the song, not the page. */
  }

  :global(.dragging) .grip {
    cursor: grabbing;
  }

  /* Phones have it in the menu. */
  @media (max-width: 599px) {
    .remove {
      display: none;
    }
  }
</style>
