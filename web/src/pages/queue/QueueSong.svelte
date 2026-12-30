<script lang="ts">
  // A song in the queue, with a handle to drag it.
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import IconButton from '$lib/ui/IconButton.svelte';
  import type { MenuItem } from '$lib/ui/Menu.svelte';
  import SongRow from '$lib/ui/SongRow.svelte';
  import type { QueueRow } from './queueList.svelte';

  interface Props {
    /** Undefined while it loads. */
    row: QueueRow | undefined;
    at: number;
    current: boolean;
    /** It's above the current song. */
    played: boolean;
    last: boolean;
    /** How many pixels it makes room for the song that someone drags. */
    offset: number;
    /** Someone drags it, so its place is empty. */
    lifted: boolean;
    onplay: () => void;
    onmove: (to: number) => void;
    /** Puts it after the current song. */
    onnext: () => void;
    onremove: () => void;
    ongrip: (event: PointerEvent) => void;
    onkey: (event: KeyboardEvent) => void;
  }

  let {
    row,
    at,
    current,
    played,
    last,
    offset,
    lifted,
    onplay,
    onmove,
    onnext,
    onremove,
    ongrip,
    onkey,
  }: Props = $props();

  const title = $derived(row?.track.title ?? '');
  const items: MenuItem[] = $derived([
    ...(current ? [] : [{ label: 'Play next', run: onnext }]),
    { label: 'Move up', run: () => onmove(at - 1), disabled: at === 0 },
    { label: 'Move down', run: () => onmove(at + 1), disabled: last },
    // The current song can only be skipped.
    ...(current ? [] : [{ label: 'Remove from queue', run: onremove }]),
  ]);
</script>

<div
  class={['row', { current, played, lifted }]}
  data-row={at}
  style:transform={offset ? `translateY(${offset}px)` : null}
>
  <div class="song"><SongRow track={row?.track} {current} {onplay} first={items} /></div>
  {#if row}
    <span class={['remove', { hidden: current }]}>
      <IconButton
        label={`Remove ${title}`}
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
      aria-label={`Move ${title}`}
      aria-describedby="queue-grip"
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
