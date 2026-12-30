<script lang="ts">
  // The top of every page. It also sets the title of the browser tab.
  import type { Snippet } from 'svelte';
  import Cover from './Cover.svelte';
  import { glyphs } from './glyphs';
  import Icon from './Icon.svelte';

  interface Props {
    title: string;
    /** A better title for the browser tab, such as "Albums" in the library. */
    tab?: string;
    /** Short facts, such as "2019 · 12 songs · 48 min". */
    detail?: string;
    /** The page above this one. */
    back?: { label: string; href: string };
    /** Shows a large cover, for an album, artist, or playlist. */
    cover?: { src?: string | string[]; round?: boolean };
    /** A line under the title, such as links to the artist. */
    byline?: Snippet;
    /** Buttons, such as Play. */
    actions?: Snippet;
  }

  let { title, tab = title, detail, back, cover, byline, actions }: Props = $props();
</script>

<svelte:head><title>{tab} · Yamusi</title></svelte:head>

{#if back}
  <a class="back" href={back.href}><Icon d={glyphs.back} size={18} stroke={2.2} />{back.label}</a>
{/if}
<header class={{ hero: cover }}>
  {#if cover}
    <div class="cover"><Cover src={cover.src} name={title} round={cover.round} pixels={220} eager /></div>
  {/if}
  <div class="text">
    <h1 dir="auto">{title}</h1>
    {#if byline}<p dir="auto">{@render byline()}</p>{/if}
    {#if detail}<p class="muted">{detail}</p>{/if}
    {#if actions}<div class="actions">{@render actions()}</div>{/if}
  </div>
</header>

<style>
  .back {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    min-height: var(--tap);
    margin: -8px 0 0 -4px;
    color: var(--muted);
    font-weight: var(--bold);
    text-decoration: none;
  }

  @media (hover: hover) {
    .back:hover {
      text-decoration: underline;
    }
  }

  header {
    margin-bottom: 18px;
  }

  .hero {
    display: flex;
    align-items: flex-end;
    gap: 24px;
    margin-top: 4px;
  }

  .cover {
    flex: none;
    width: 200px;
  }

  .text {
    flex: 1;
    min-width: 0;
  }

  h1 {
    overflow-wrap: anywhere;
  }

  p {
    margin-top: 6px;
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-top: 14px;
  }

  @media (max-width: 599px) {
    .hero {
      flex-direction: column;
      align-items: flex-start;
      gap: 14px;
    }

    .cover {
      width: min(100%, 220px);
    }

    .hero .text {
      width: 100%;
    }
  }
</style>
