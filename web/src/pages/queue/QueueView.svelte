<script lang="ts">
  // The songs of one stream, also the played ones above the current one.
  import { onMount, tick, untrack } from 'svelte';
  import { actions } from '$lib/actions.svelte';
  import { api, call } from '$lib/api/client';
  import type { QueueInfo, QueueItem, Stream } from '$lib/api/types';
  import { count, facts } from '$lib/format';
  import { live } from '$lib/live.svelte';
  import { questions } from '$lib/questions.svelte';
  import { router } from '$lib/router.svelte';
  import OrderButton from '$lib/player/OrderButton.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Cover from '$lib/ui/Cover.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import { songHeight } from '$lib/ui/SongRow.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import { Dragging, type Drag } from './dragging.svelte';
  import { goal, origin, type Shift } from './order';
  import { queueOf, type QueueRow } from './queueList.svelte';
  import QueueSong from './QueueSong.svelte';

  /** The page shows this component anew for another stream. */
  let { stream }: { stream: Stream } = $props();

  const none: QueueInfo = { length: 0, index: 0, version: 0, shuffle: false, repeat: 'off' };
  const queue = $derived(stream.queue ?? none);
  const list = untrack(() => queueOf(stream));

  /** The row that the arrow keys carry, until the key goes up. */
  let carry = $state.raw<(Shift & { id: string }) | null>(null);
  let said = $state('');
  let box = $state<HTMLElement>();
  let away = $state<'up' | 'down' | null>(null);

  const dragging = new Dragging({
    rowHeight: songHeight,
    total: () => list.total ?? 0,
    ondrop: (drag) => void move(drag, drag.row.id),
  });
  const drag = $derived(dragging.now);

  const index = $derived(list.current(queue));
  const shownIndex = $derived(carry ? goal(index, carry) : index);

  // The live state tells about a change a moment before the rows are here, so the mark waits.
  let marked = '';
  const currentId = $derived.by(() => {
    const row = list.at(index);
    if (row && Math.max(row.version, list.version) >= queue.version) marked = row.id;
    return marked;
  });

  // On its own, because a new state arrives for every change in the house, also during a drag.
  const version = $derived(queue.version);
  $effect(() => {
    void version;
    untrack(() => {
      // Somebody else changed the queue, so the row may not be where it was picked up.
      if (version > list.version) {
        dragging.cancel();
        carry = null;
      }
      list.follow(version);
    });
  });

  onMount(() => {
    if (list.total !== null) list.reload();
    const stop = live.onChanged(['library', 'favorites'], () => list.reload());
    const page = box?.closest('main');
    page?.addEventListener('scroll', look, { passive: true });
    return () => {
      stop();
      page?.removeEventListener('scroll', look);
      dragging.cancel();
    };
  });

  // Opens at the current song. Back returns to where the person was.
  let opened = false;
  $effect(() => {
    if (list.total === null || opened) return;
    opened = true;
    requestAnimationFrame(() => {
      if (router.scrolled === 0) show(false);
      look();
    });
  });
  $effect(() => {
    void shownIndex;
    void tick().then(look);
  });

  /** Where the current song is on the page, in pixels from the top of the screen. */
  function place() {
    const page = box?.closest('main');
    if (!box || !page) return null;
    const view = page.getBoundingClientRect();
    const top = box.getBoundingClientRect().top + shownIndex * songHeight;
    return { page, top: top - view.top, height: view.height };
  }

  /** Scrolls to the current song, unless it's in the upper part of the screen already. */
  function show(always: boolean) {
    const at = place();
    if (!at || (!always && at.top < at.height * 0.6)) return;
    at.page.scrollTop += at.top - at.height * 0.3;
  }

  function look() {
    const at = place();
    if (!at || !list.total) away = null;
    else if (at.top + songHeight <= 0) away = 'up';
    else away = at.top >= at.height ? 'down' : null;
  }

  function rowAt(at: number): QueueRow | undefined {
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
    const before = list.at(next)?.id;
    said = `${row.track.title}: ${to + 1} of ${list.total}`;
    await list.move({ from, to }, queue.version, async () => {
      const behind = before ?? (next < (list.total ?? 0) ? await idAt(next) : undefined);
      return actions.moveInQueue(stream, row.id, behind);
    });
  }

  /** The entry at a place that the page hasn't loaded, such as below the screen. */
  async function idAt(offset: number): Promise<string | undefined> {
    const params = { path: { id: stream.id }, query: { offset, limit: 1 } };
    const page = await call(api.GET('/api/v1/streams/{id}/queue', { params })).catch(() => null);
    return page?.items[0]?.id;
  }

  /** Moves a row from the menu, and keeps the focus on it. */
  async function step(from: number, to: number) {
    void move({ from, to });
    await tick();
    const row = box?.querySelector<HTMLElement>(`[data-row="${to}"]`);
    row?.querySelector<HTMLElement>('[aria-haspopup]')?.focus();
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

  function pick(event: PointerEvent, row: QueueRow, at: number) {
    const element = (event.currentTarget as HTMLElement).closest<HTMLElement>('[data-row]');
    if (box && element) dragging.start(event, box, element, row, at);
  }

  async function clear() {
    const answer = await questions.ask({
      title: 'Clear the queue?',
      body: 'Only the current song stays.',
      options: [{ id: 'clear', label: 'Clear queue' }],
    });
    if (answer) await actions.clearQueue(stream);
  }

  const remove = (row: QueueItem) => void actions.removeFromQueue(stream, [row.id]);
</script>

{#snippet floating({ row, left, top, width }: Drag)}
  <div class="floating" style:left={`${left}px`} style:top={`${top}px`} style:width={`${width}px`}>
    <Cover src={row.track.artUrl} name={row.track.album || row.track.title} pixels={44} />
    <span>
      <strong class="clip">{row.track.title}</strong>
      <span class="clip muted">{row.track.artist}</span>
    </span>
    <Icon d={glyphs.grip} size={22} stroke={2.2} />
  </div>
{/snippet}

<PageHeader title="Queue" detail={facts(queue.from, count(queue.length, 'song'))}>
  {#snippet actions()}
    <div class="order">
      <OrderButton kind="shuffle" {stream} {queue} />
      <OrderButton kind="repeat" {stream} {queue} />
    </div>
    <Button disabled={queue.length < 2} onclick={clear}>Clear queue</Button>
  {/snippet}
</PageHeader>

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
  <VirtualList {list} label="Queue" rowHeight={songHeight}>
    {#snippet item(_, at)}
      {const row = $derived(rowAt(at))}
      <QueueSong
        {row}
        {at}
        current={row !== undefined && row.id === currentId}
        played={at < shownIndex}
        last={at + 1 === list.total}
        offset={offset(at)}
        lifted={drag?.from === at}
        onplay={() => row && actions.jump(row)}
        onmove={(to) => step(at, to)}
        onnext={() => step(at, at < index ? index : index + 1)}
        onremove={() => row && remove(row)}
        ongrip={(event) => row && pick(event, row, at)}
        onkey={(event) => gripKey(event, at)}
      />
    {/snippet}
  </VirtualList>
</div>
{#if drag}{@render floating(drag)}{/if}

{#if away && !drag}
  <div class="jump">
    <button type="button" onclick={() => show(true)}>
      <span class={away}><Icon d={glyphs.down} size={18} stroke={2.4} /></span>
      Current song
    </button>
  </div>
{/if}
<p class="visually-hidden" role="status">{said}</p>
<p id="queue-grip" class="visually-hidden">Use the up and down arrow keys</p>

<style>
  /* The icons line up with the title, not their round buttons. */
  .order {
    display: flex;
    gap: 4px;
    margin-left: -10px;
  }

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

  .jump {
    position: sticky;
    bottom: -20px; /* Within the padding of the page. */
    display: flex;
    justify-content: center;
    height: 0;
    pointer-events: none;
  }

  .jump button {
    position: absolute;
    bottom: 12px;
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: var(--tap);
    padding: 0 18px;
    border: 0;
    border-radius: 22px;
    color: var(--on-invert);
    background: var(--invert);
    font-weight: var(--bold);
    box-shadow: 0 4px 16px rgb(0 0 0 / 0.35);
    pointer-events: auto;
  }

  .jump span {
    display: flex;
  }

  .up {
    transform: rotate(180deg);
  }
</style>
