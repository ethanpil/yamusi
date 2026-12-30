<script lang="ts" module>
  /** The element that scrolls something, or null for the window. */
  export function scroller(of: HTMLElement): HTMLElement | null {
    for (let parent = of.parentElement; parent; parent = parent.parentElement) {
      if (/auto|scroll/.test(getComputedStyle(parent).overflowY)) return parent;
    }
    return null;
  }
</script>

<script lang="ts" generics="T">
  // Shows a list of any length and keeps only what is on the screen in the page. All rows have the
  // same height. The list scrolls with the page, so anything can be above it.
  import { onMount, untrack, type Snippet } from 'svelte';
  import type { Paged } from '$lib/paged.svelte';
  import Button from './Button.svelte';
  import Waiting from './Waiting.svelte';

  interface Props {
    list: Paged<T>;
    label: string;
    /** One item. It is undefined while it loads. */
    item: Snippet<[T | undefined, number]>;
    /** What to show if the list is empty. */
    empty?: Snippet;
    /** The height of a row. In a grid, only the part that doesn't grow with the width. */
    rowHeight: number;
    /** Makes a grid of squares, such as covers, that are at least this wide. */
    minWidth?: number;
    gap?: number;
    /** Tells which item is the first on the screen. */
    first?: number;
  }

  let { list, label, item, empty, rowHeight, minWidth, gap = 0, first = $bindable(0) }: Props = $props();

  /** Rows to have ready above and below the screen. */
  const spare = 4;
  /** People who scroll fast pass thousands of rows. Load only where they stop. */
  const restMs = 80;

  let box = $state<HTMLElement>();
  let width = $state(0);
  let top = $state(0); // How far the list has scrolled past the top of the screen.
  let height = $state(0);

  const total = $derived(list.total ?? 0);
  const columns = $derived(
    minWidth && width ? Math.max(1, Math.floor((width + gap) / (minWidth + gap))) : 1,
  );
  const rowGap = $derived(minWidth ? gap + 2 : gap);
  const pitch = $derived(
    (minWidth ? (width - gap * (columns - 1)) / columns : 0) + rowHeight + rowGap,
  );
  const rows = $derived(Math.ceil(total / columns));
  const firstRow = $derived(Math.max(0, Math.min(Math.floor(top / pitch) - spare, rows - 1)));
  const lastRow = $derived(Math.min(rows, Math.ceil((top + height) / pitch) + spare));
  const from = $derived(firstRow * columns);
  const to = $derived(Math.max(from, Math.min(total, lastRow * columns)));
  const indexes = $derived(Array.from({ length: to - from }, (_, i) => from + i));

  $effect(() => {
    void [list.round, from, to];
    const known = untrack(() => list.total !== null);
    const load = () => untrack(() => list.need(from, Math.max(from, to - 1)));
    if (!known || untrack(() => list.at(from) !== undefined && list.at(to - 1) !== undefined)) {
      load(); // At once, because there is little to load, or only an old round to renew.
      return;
    }
    const timer = setTimeout(load, restMs);
    return () => clearTimeout(timer);
  });

  function measure() {
    if (!box) return;
    const at = box.getBoundingClientRect();
    const screen = scroller(box)?.getBoundingClientRect() ?? { top: 0, height: innerHeight };
    width = at.width;
    top = screen.top - at.top;
    height = screen.height;
  }

  $effect(() => {
    first = Math.max(0, Math.min(Math.floor((top + 1) / pitch) * columns, total - 1));
  });

  /** Scrolls to an item. */
  export function show(index: number): void {
    if (!box) return;
    measure();
    (scroller(box) ?? document.documentElement).scrollTop +=
      Math.floor(index / columns) * pitch - top;
    measure();
  }

  onMount(() => {
    measure();
    const parent = box && scroller(box);
    const watcher = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(measure);
    if (box) watcher?.observe(box);
    if (parent) watcher?.observe(parent);
    const target = parent ?? window;
    target.addEventListener('scroll', measure, { passive: true });
    return () => {
      watcher?.disconnect();
      target.removeEventListener('scroll', measure);
    };
  });
</script>

<div bind:this={box} aria-busy={list.total === null && !list.problem}>
  {#if list.problem}
    <div class="problem" role="alert">
      <p>{list.problem}</p>
      <Button onclick={() => list.retry()}>Try again</Button>
    </div>
  {/if}
  {#if list.total === null}
    {#if !list.problem}<Waiting />{/if}
  {:else if list.total === 0}
    {@render empty?.()}
  {:else if total}
    <div class="all" style:height={`${rows * pitch - rowGap}px`}>
      <ul
        aria-label={label}
        style:transform={`translateY(${firstRow * pitch}px)`}
        style:grid-template-columns={`repeat(${columns}, minmax(0, 1fr))`}
        style:grid-auto-rows={`${pitch - rowGap}px`}
        style:gap={`${rowGap}px ${gap}px`}
      >
        {#each indexes as index (index)}
          <li aria-setsize={total} aria-posinset={index + 1}>
            {@render item(list.at(index), index)}
          </li>
        {/each}
      </ul>
    </div>
  {/if}
</div>

<style>
  .all {
    position: relative;
    contain: layout;
  }

  ul {
    display: grid;
    position: absolute;
    inset: 0 0 auto;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    min-width: 0;
  }

  /* It stays on the screen, because the part that didn't load can be far from the top. */
  .problem {
    position: sticky;
    top: 0;
    z-index: 1;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 12px;
    padding: 12px 0;
    background: var(--panel);
  }
</style>
