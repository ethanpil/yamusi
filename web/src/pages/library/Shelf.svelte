<script lang="ts">
  // A row of cards that scrolls sideways, with a title.
  import { isolated } from '$lib/bidi';
  import type { Snippet } from 'svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';

  interface Props {
    title: string;
    /** The page with the whole list. */
    href?: string;
    /** One li for each card. */
    children: Snippet;
  }

  let { title, href, children }: Props = $props();

  const forward = 'M9 5l7 7-7 7';
  let row = $state<HTMLElement>();
  let canBack = $state(false);
  let canGo = $state(false);

  function measure() {
    if (!row) return;
    canBack = row.scrollLeft > 1;
    canGo = row.scrollLeft + row.clientWidth < row.scrollWidth - 1;
  }

  $effect(() => {
    if (!row || typeof ResizeObserver === 'undefined') return;
    const watcher = new ResizeObserver(measure);
    watcher.observe(row);
    return () => watcher.disconnect();
  });

  // Cards come and go without a change of the row's own size.
  $effect(() => {
    if (!row) return;
    const watcher = new MutationObserver(measure);
    watcher.observe(row, { childList: true });
    return () => watcher.disconnect();
  });

  function turn(pages: number) {
    if (!row) return;
    const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
    row.scrollBy({ left: pages * row.clientWidth * 0.9, behavior: calm ? 'auto' : 'smooth' });
  }
</script>

<section>
  <header>
    <h2>{#if href}<a {href}>{title}</a>{:else}{title}{/if}</h2>
    {#if canBack || canGo}
      <!-- Fingers swipe, and the keyboard moves from card to card. -->
      <div class="turn">
        <IconButton label={`Back in ${isolated(title)}`} icon={glyphs.back} size={20} tabindex={-1} disabled={!canBack} onclick={() => turn(-1)} />
        <IconButton label={`More of ${isolated(title)}`} icon={forward} size={20} tabindex={-1} disabled={!canGo} onclick={() => turn(1)} />
      </div>
    {/if}
  </header>
  <ul bind:this={row} aria-label={title} onscroll={measure}>{@render children()}</ul>
</section>

<style>
  section {
    margin-bottom: 24px;
  }

  header {
    display: flex;
    align-items: center;
    min-height: var(--tap);
    margin-bottom: 4px;
  }

  h2 {
    flex: 1;
  }

  h2 a {
    display: inline-flex;
    align-items: center;
    min-height: var(--tap);
    color: inherit;
    text-decoration: none;
  }

  @media (hover: hover) {
    h2 a:hover {
      text-decoration: underline;
    }
  }

  .turn {
    display: none;
  }

  @media (hover: hover) {
    .turn {
      display: flex;
    }
  }

  /* As wide as the page, and with room for the focus ring. */
  ul {
    display: grid;
    grid-auto-flow: column;
    grid-auto-columns: 160px;
    justify-content: start;
    gap: 16px;
    margin: 0 -24px;
    padding: 6px 24px;
    overflow-x: auto;
    list-style: none;
    scrollbar-width: none;
    scroll-padding: 0 24px;
  }

  ul > :global(li) {
    min-width: 0;
  }

  @media (max-width: 999px) {
    ul {
      grid-auto-columns: 144px;
      gap: 14px;
      margin: 0 -16px;
      padding: 6px 16px;
      scroll-padding: 0 16px;
    }
  }
</style>
