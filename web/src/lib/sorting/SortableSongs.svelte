<script lang="ts">
  // Songs that people put in order: with a handle to drag, the arrow keys, or the menu.
  import Line from '$lib/ui/Line.svelte';
  import { isolated } from '$lib/bidi';
  import { onDestroy, tick, type Snippet } from 'svelte';
  import type { Track } from '$lib/api/types';
  import { toasts } from '$lib/toasts.svelte';
  import Cover from '$lib/ui/Cover.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import type { MenuItem } from '$lib/ui/Menu.svelte';
  import { songHeight } from '$lib/ui/SongRow.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import { Dragging, type Drag } from './dragging.svelte';
  import type { MovableList, SongEntry } from './movable.svelte';
  import { goal, origin, type Shift } from './order';
  import SortableSong from './SortableSong.svelte';

  interface Props {
    list: MovableList;
    label: string;
    /** The version of the list on the server, if it counts them. */
    version?: number;
    /** The song that plays, for a queue. It can't be removed, and those above it were played. */
    current?: { id: string; index: number };
    /** The second line of a song. The artist by default. */
    detail?: (track: Track) => string;
    /** The first entries in the menu of a song, which is at this place while the menu opens. */
    first?: (row: SongEntry, at: number) => MenuItem[];
    /** The menu entry that removes a song, such as "Remove from queue". */
    removal: string;
    onplay: (row: SongEntry) => void;
    /** Puts a song before another one, or at the end. Returns whether it worked. */
    onmove: (row: SongEntry, before?: string) => Promise<boolean>;
    onremove: (row: SongEntry) => void;
    empty?: Snippet;
  }

  let {
    list,
    label,
    version = 0,
    current,
    detail,
    first = () => [],
    removal,
    onplay,
    onmove,
    onremove,
    empty,
  }: Props = $props();

  const hint = $props.id();
  /** The row that the arrow keys carry, until the key goes up. */
  let carry = $state.raw<(Shift & { id: string }) | null>(null);
  let said = $state('');
  let box = $state<HTMLElement>();

  const dragging = new Dragging({
    rowHeight: songHeight,
    total: () => list.total ?? 0,
    ondrop: (drag) => void move(drag, drag.row.id),
  });
  const drag = $derived(dragging.now);

  // Somebody else changed the list, so another song is where this one was picked up.
  $effect(() => {
    if (drag && moved(drag.from, drag.row.id)) dragging.cancel();
    if (carry && moved(carry.from, carry.id)) carry = null;
  });
  onDestroy(dragging.cancel);

  function moved(at: number, id: string): boolean {
    const row = list.at(at);
    return row !== undefined && row.id !== id;
  }

  /** Where the row at this place is shown while the arrow keys carry one. */
  export function shown(at: number): number {
    return carry ? goal(at, carry) : at;
  }

  /** Whether someone drags a song now. */
  export function busy(): boolean {
    return drag !== null;
  }

  /**
   * Moves a song from the menu, and keeps the focus on it. The list may have changed while the menu
   * was open, so the place is only where to look first.
   */
  export async function send(row: SongEntry, near: number, target: (from: number) => number) {
    const from = list.find(row.id, near);
    if (from < 0) return;
    const to = target(from);
    void move({ from, to });
    await tick();
    const element = box?.querySelector<HTMLElement>(`[data-row="${to}"]`);
    element?.querySelector<HTMLElement>('[aria-haspopup]')?.focus();
  }

  function rowAt(at: number): SongEntry | undefined {
    return list.at(carry ? origin(at, carry) : at);
  }

  /** How far a row makes room for the one that someone drags. */
  function offset(at: number): number {
    return drag ? (goal(at, drag) - at) * songHeight : 0;
  }

  /** Moves a row, if it's still there. The list shows it right away. */
  async function move({ from, to }: Shift, id = list.at(from)?.id) {
    const row = list.at(from);
    if (!row || row.id !== id || from === to || to < 0 || to >= (list.total ?? 0)) return;
    const next = to > from ? to + 1 : to;
    // Pages that aren't on the screen don't follow what others change, so the server knows better.
    const before = list.isNear(next) ? list.at(next)?.id : undefined;
    said = `${isolated(row.track.title)}: ${to + 1} of ${list.total}`;
    await list.move({ from, to }, version, async () => {
      try {
        const behind = before ?? (next < (list.total ?? 0) ? await list.idAt(next) : undefined);
        return await onmove(row, behind);
      } catch (error) {
        toasts.error(error);
        return false;
      }
    });
  }

  async function gripKey(event: KeyboardEvent, at: number) {
    if (event.key === 'Escape' && carry) {
      const { from } = carry;
      event.preventDefault();
      carry = null;
      await focusGrip(from);
      return;
    }
    const by = { ArrowUp: -1, ArrowDown: 1 }[event.key];
    if (!by || drag) return;
    event.preventDefault();
    // A key that is held after the row was let go would pick up another one.
    if (!carry && event.repeat) return;
    const to = at + by;
    const id = carry?.id ?? list.at(at)?.id;
    if (!id || to < 0 || to >= (list.total ?? 0)) return;
    carry = { id, from: carry?.from ?? at, to };
    await focusGrip(to);
  }

  async function focusGrip(at: number) {
    await tick();
    const grip = box?.querySelector<HTMLElement>(`[data-row="${at}"] [data-grip]`);
    grip?.focus({ preventScroll: true });
    grip?.scrollIntoView({ block: 'nearest' });
  }

  /** The key went up, or the focus left the list. */
  function commit() {
    if (!carry) return;
    const shift = carry;
    carry = null;
    void move(shift, shift.id);
  }

  function left(event: FocusEvent) {
    const to = event.relatedTarget as Element | null;
    if (carry && !to?.hasAttribute('data-grip')) commit();
  }

  function pick(event: PointerEvent, row: SongEntry, at: number) {
    const element = (event.currentTarget as HTMLElement).closest<HTMLElement>('[data-row]');
    if (box && element) dragging.start(event, box, element, row, at);
  }

  /** The next song moves up to where the button was, and a double tap must not remove it, too. */
  const settleMs = 400;
  let removedAt = -settleMs;

  function cross(row: SongEntry) {
    if (performance.now() - removedAt < settleMs) return;
    removedAt = performance.now();
    onremove(row);
  }

  /** Works on this very song, because another one can take its row while the menu is open. */
  function menu(row: SongEntry, at: number): MenuItem[] {
    return [
      ...first(row, at),
      { label: 'Move up', run: () => send(row, at, (from) => from - 1), disabled: at === 0 },
      {
        label: 'Move down',
        run: () => send(row, at, (from) => from + 1),
        disabled: at + 1 === list.total,
      },
      // The current song can only be skipped.
      ...(row.id === current?.id ? [] : [{ label: removal, run: () => onremove(row) }]),
    ];
  }
</script>

{#snippet floating({ row, left, top, width }: Drag)}
  <div class="floating" style:left={`${left}px`} style:top={`${top}px`} style:width={`${width}px`}>
    <Cover src={row.track.artUrl} name={row.track.album || row.track.title} pixels={44} />
    <span>
      <strong class="clip" dir="auto">{row.track.title}</strong>
      <span class="muted"><Line text={detail?.(row.track) ?? row.track.artist} /></span>
    </span>
    <Icon d={glyphs.grip} size={22} stroke={2.2} />
  </div>
{/snippet}

<!-- svelte-ignore a11y_no_static_element_interactions (it only listens to what the rows start) -->
<div
  bind:this={box}
  class={{ dragging: drag }}
  onpointermove={dragging.move}
  onpointerup={dragging.drop}
  onpointercancel={dragging.cancel}
  onkeyup={(event) => event.key.startsWith('Arrow') && commit()}
  onfocusout={left}
>
  <VirtualList {list} {label} rowHeight={songHeight} {empty}>
    {#snippet item(_, at)}
      {const row = $derived(rowAt(at))}
      <SortableSong
        track={row?.track}
        {at}
        {hint}
        detail={row && detail?.(row.track)}
        menu={row ? menu(row, at) : []}
        current={current && row?.id === current.id}
        played={current !== undefined && at < shown(current.index)}
        offset={offset(at)}
        lifted={drag?.from === at}
        onplay={() => row && onplay(row)}
        onremove={() => row && cross(row)}
        ongrip={(event) => row && pick(event, row, at)}
        onkey={(event) => gripKey(event, at)}
      />
    {/snippet}
  </VirtualList>
</div>
{#if drag}{@render floating(drag)}{/if}
<p class="visually-hidden" role="status">{said}</p>
<p id={hint} class="visually-hidden">Use the up and down arrow keys</p>

<style>
  .dragging {
    cursor: grabbing;
    user-select: none;
  }

  .floating {
    position: fixed;
    z-index: 10;
    display: flex;
    align-items: center;
    gap: 12px;
    height: 60px;
    padding: 0 11px 0 8px;
    border-radius: 12px;
    background: var(--raised);
    box-shadow: 0 8px 28px rgb(0 0 0 / 0.35);
    pointer-events: none;
  }

  .floating > span {
    flex: 1;
    min-width: 0;
    line-height: 1.3;
  }

  .floating > :global(:first-child) {
    flex: none;
    width: 44px;
  }

  .floating strong,
  .floating span span {
    display: block;
  }

  .floating span span {
    font-size: var(--size-s);
  }
</style>
