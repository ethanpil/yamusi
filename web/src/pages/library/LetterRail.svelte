<script lang="ts">
  // The letters beside a long list. Slide along them, or press an arrow or letter key, to jump.
  import { onMount, tick } from 'svelte';
  import type { Letter } from '$lib/api/types';
  import { scroller } from '$lib/ui/VirtualList.svelte';
  import { labels, letterAt, letterFor, letterOf } from './letters';

  interface Props {
    letters: Letter[];
    /** The first item on the screen. */
    first: number;
    onjump: (index: number) => void;
  }

  let { letters, first, onjump }: Props = $props();

  const margin = 8;
  const smallest = 160;

  let rail = $state<HTMLElement>();
  let height = $state(0);
  let above = $state(0);
  /** The letter that someone chose. The end of the list may be too short to scroll to it. */
  let held = $state<number | null>(null);
  let sliding = $state(false);

  const at = $derived(Math.min(held ?? letterOf(letters, first), letters.length - 1));
  const shown = $derived(labels(letters, height));

  /** As high as the room below the page's header, and always there: it must not move under a finger
   * when the page starts to scroll. */
  function measure() {
    const parent = rail && scroller(rail);
    const list = rail?.parentElement;
    if (!parent || !list) return;
    above =
      list.getBoundingClientRect().top - parent.getBoundingClientRect().top + parent.scrollTop;
    height = parent.clientHeight - above - margin;
  }

  onMount(() => {
    measure();
    const parent = rail && scroller(rail);
    if (!parent || typeof ResizeObserver === 'undefined') return;
    const watcher = new ResizeObserver(measure);
    watcher.observe(parent);
    return () => watcher.disconnect();
  });

  /** Whether the list moves because of a jump. */
  let jumping = false;
  $effect(() => {
    void first;
    if (!jumping) held = null; // Someone scrolled the list, so its place counts again.
  });

  function jump(to: number) {
    if (held === to) return;
    held = to;
    jumping = true;
    onjump(letters[to]?.offset ?? 0);
    void tick().then(() => (jumping = false));
  }

  function slide(event: PointerEvent) {
    const box = rail?.getBoundingClientRect();
    if (box) jump(letterAt(letters, event.clientY - box.top, box.height));
  }

  function press(event: PointerEvent) {
    if (event.button !== 0) return;
    rail?.setPointerCapture(event.pointerId);
    sliding = true;
    held = null;
    slide(event);
  }

  function release() {
    sliding = false;
    held = null;
  }

  function key(event: KeyboardEvent) {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    const goal = letterFor(letters, at, event.key);
    if (goal === null) return;
    event.preventDefault();
    jump(goal);
  }
</script>

<div
  bind:this={rail}
  class={['rail', { hidden: height < smallest || letters.length < 2 }]}
  style:top={`${above}px`}
  style:height={`${Math.max(0, height)}px`}
  role="slider"
  tabindex="0"
  aria-label="Letter"
  aria-orientation="vertical"
  aria-valuemin={0}
  aria-valuemax={Math.max(0, letters.length - 1)}
  aria-valuenow={Math.max(0, at)}
  aria-valuetext={letters[at]?.letter}
  onpointerdown={press}
  onpointermove={(event) => sliding && slide(event)}
  onpointerup={release}
  onpointercancel={release}
  onkeydown={key}
  onblur={() => (held = null)}
>
  {#each shown as label, i (letters[i]?.letter)}
    <span class={{ at: i === at }}>{label}</span>
  {/each}
  {#if sliding}
    <strong style:top={`${((at + 0.5) / letters.length) * 100}%`}>{letters[at]?.letter}</strong>
  {/if}
</div>

<style>
  .rail {
    position: sticky;
    flex: none;
    display: flex;
    flex-direction: column;
    width: var(--tap);
    margin-right: -20px; /* Into the page's margin. */
    border-radius: 22px;
    color: var(--muted);
    font-size: 11px;
    font-weight: var(--bold);
    line-height: 1;
    text-align: center;
    touch-action: none;
    user-select: none;
    cursor: pointer;
  }

  .hidden {
    visibility: hidden;
  }

  .rail:focus-visible {
    outline-offset: -3px;
  }

  span {
    flex: 1 1 0;
    display: grid;
    place-items: center;
    min-height: 0;
  }

  .at {
    color: var(--accent-text);
    font-size: 14px;
    font-weight: var(--heavy);
  }

  @media (hover: hover) {
    .rail:hover {
      background: var(--card);
    }
  }

  strong {
    position: absolute;
    right: 100%;
    display: grid;
    place-items: center;
    width: 64px;
    height: 64px;
    margin-right: 8px;
    border-radius: 50%;
    background: var(--accent);
    color: var(--on-accent);
    font-size: 30px;
    font-weight: var(--heavy);
    transform: translateY(-50%);
    pointer-events: none;
  }

  @media (max-width: 999px) {
    .rail {
      margin-right: -16px;
    }
  }
</style>
