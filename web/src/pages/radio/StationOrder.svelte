<script lang="ts">
  // Puts the saved stations in another order, with a mouse, finger, or keyboard.
  import { isolated } from '$lib/bidi';
  import { onDestroy, tick } from 'svelte';
  import { api, call } from '$lib/api/client';
  import type { Station } from '$lib/api/types';
  import { Dragging } from '$lib/sorting/dragging.svelte';
  import { goal, type Shift } from '$lib/sorting/order';
  import { toasts } from '$lib/toasts.svelte';
  import Cover from '$lib/ui/Cover.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';

  interface Props {
    /** The saved order. */
    items: Station[];
    /** Runs when the server refused a move. */
    onfail: () => void;
  }

  let { items, onfail }: Props = $props();

  const rowHeight = 60;
  /** Our order, while moves are on their way. */
  let moved = $state.raw<Station[] | null>(null);
  const list = $derived(moved ?? items);
  let sending = 0;
  let last: Promise<unknown> = Promise.resolve();
  let said = $state('');
  let box = $state<HTMLElement>();

  const dragging = new Dragging<Station>({
    rowHeight,
    total: () => list.length,
    ondrop: (drag) => move(drag, drag.row.id),
  });
  const drag = $derived(dragging.now);
  onDestroy(dragging.cancel);

  // Somebody else changed the list, so another station is where this one was picked up.
  $effect(() => {
    if (drag && list[drag.from]?.id !== drag.row.id) dragging.cancel();
  });

  const offset = (at: number) => (drag ? (goal(at, drag) - at) * rowHeight : 0);

  function move({ from, to }: Shift, id: string) {
    const station = list[from];
    if (station?.id !== id || to < 0 || to >= list.length || to === from) return;
    const next = list.toSpliced(from, 1).toSpliced(to, 0, station);
    moved = next;
    said = `${isolated(station.name)}: ${to + 1} of ${next.length}`;
    sending++;
    last = last.then(() => send(id, next[to + 1]?.id));
  }

  async function send(id: string, before?: string) {
    try {
      await call(api.POST('/api/v1/stations/{id}/move', { params: { path: { id } }, body: { before } }));
    } catch (error) {
      toasts.error(error);
      moved = null;
      onfail();
    } finally {
      sending--;
    }
  }

  // The saved list arrives after the last move. Until then, ours is newer.
  $effect(() => {
    void items;
    if (!sending) moved = null;
  });

  async function gripKey(event: KeyboardEvent, at: number) {
    const by = { ArrowUp: -1, ArrowDown: 1 }[event.key];
    const station = list[at];
    if (!by || !station || drag) return;
    event.preventDefault();
    move({ from: at, to: at + by }, station.id);
    await tick();
    const grip = box?.querySelector<HTMLElement>(`[data-station="${station.id}"] button`);
    grip?.focus({ preventScroll: true });
    grip?.scrollIntoView({ block: 'nearest' });
  }

  function pick(event: PointerEvent, station: Station, at: number) {
    const row = (event.currentTarget as HTMLElement).closest('li');
    if (box && row) dragging.start(event, box, row, station, at);
  }
</script>

{#snippet face(station: Station)}
  <span class="lead"><Cover src={station.artUrl} name={station.name} pixels={44} /></span>
  <strong class="clip" dir="auto">{station.name}</strong>
{/snippet}

<ul
  bind:this={box}
  class={{ dragging: drag }}
  aria-label="My stations"
  onpointermove={dragging.move}
  onpointerup={dragging.drop}
  onpointercancel={dragging.cancel}
>
  {#each list as station, at (station.id)}
    <li
      data-station={station.id}
      class={{ lifted: drag?.row.id === station.id }}
      style:transform={offset(at) ? `translateY(${offset(at)}px)` : null}
    >
      {@render face(station)}
      <button
        type="button"
        aria-label={`Move ${isolated(station.name)}`}
        title="Drag, or press ↑ or ↓"
        onpointerdown={(event) => pick(event, station, at)}
        onkeydown={(event) => gripKey(event, at)}
      >
        <Icon d={glyphs.grip} size={22} stroke={2.2} />
      </button>
    </li>
  {/each}
</ul>
{#if drag}
  <div class="floating" style:left={`${drag.left}px`} style:top={`${drag.top}px`} style:width={`${drag.width}px`}>
    {@render face(drag.row)}
    <Icon d={glyphs.grip} size={22} stroke={2.2} />
  </div>
{/if}
<p class="visually-hidden" role="status">{said}</p>

<style>
  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li,
  .floating {
    display: flex;
    align-items: center;
    gap: 12px;
    height: 60px;
  }

  .dragging li {
    transition: transform 0.15s ease-out;
  }

  .lifted {
    visibility: hidden;
  }

  .lead {
    flex: none;
    width: 44px;
  }

  strong {
    flex: 1;
    min-width: 0;
  }

  .floating {
    position: fixed;
    z-index: 1;
    padding-right: 11px;
    border-radius: 12px;
    background: var(--raised);
    box-shadow: 0 8px 28px rgb(0 0 0 / 0.35);
    pointer-events: none;
  }

  button {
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
    touch-action: none; /* A finger drags the station, not the page. */
  }

  .dragging button {
    cursor: grabbing;
  }
</style>
