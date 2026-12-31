<script lang="ts">
  import Line from './Line.svelte';
  import { isolated } from '$lib/bidi';
  import Cover from './Cover.svelte';
  import { glyphs, solids } from './glyphs';
  import Icon from './Icon.svelte';
  import IconButton from './IconButton.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';

  interface Props {
    /** The page it leads to. Without one, the whole card plays. */
    href?: string;
    title: string;
    /** The second line, such as the artist. */
    detail?: string;
    art?: string | string[];
    /** For people. */
    round?: boolean;
    /** Adds a play button to the cover. */
    onplay?: () => void;
    /** The selected zones hear it. */
    current?: boolean;
    /** Adds a menu to the corner of the cover. */
    menu?: MenuItem[];
  }

  let { href, title, detail = '', art, round, onplay, current = false, menu }: Props = $props();
</script>

<!-- The height is fixed for long lists: the cover, and cardText from CardGrid. -->
<article class="card">
  <Cover src={art} name={title} {round} pixels={220} />
  {#if href}
    <a {href} class="title clip" dir="auto" {title}>{title}</a>
  {:else}
    <button type="button" class="title clip" dir="auto" {title} aria-current={current || undefined} onclick={onplay}>
      {title}
    </button>
  {/if}
  <span class="detail"><Line text={detail} /></span>
  {#if !href}
    <div class="play" aria-hidden="true">
      <span class={{ current }}>
        <Icon d={current ? glyphs.volume : solids.play} solid={!current} size={current ? 22 : 18} stroke={2.2} />
      </span>
    </div>
  {:else if onplay}
    <div class="play">
      <IconButton label={`Play ${isolated(title)}`} icon={solids.play} solid size={18} onclick={onplay} />
    </div>
  {/if}
  {#if menu}<div class="menu"><Menu label={`More for ${isolated(title)}`} items={menu} /></div>{/if}
</article>

<style>
  .card {
    position: relative;
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .title {
    margin-top: 9px;
    padding: 0;
    border: 0;
    background: none;
    text-align: left;
    color: inherit;
    font-weight: var(--bold);
    line-height: 22px;
    text-decoration: none;
  }

  /* The whole card is the link or button. */
  .title::after {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: var(--radius-s);
  }

  .title:focus-visible {
    outline: none;
  }

  .title:focus-visible::after {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }

  @media (hover: hover) {
    .card:hover .title {
      text-decoration: underline;
    }
  }

  .detail {
    height: 20px;
    color: var(--muted);
    font-size: var(--size-s);
    line-height: 20px;
  }

  /* Over the lower right corner of the cover, which is as high as the card is wide. */
  .play {
    position: absolute;
    top: 0;
    right: 0;
    display: flex;
    align-items: flex-end;
    justify-content: flex-end;
    width: 100%;
    aspect-ratio: 1;
    padding: 8px;
    pointer-events: none;
  }

  .play span {
    display: grid;
    place-items: center;
    width: var(--tap);
    height: var(--tap);
    border-radius: 50%;
  }

  .play .current {
    background: var(--accent);
    color: var(--on-accent);
  }

  /* The upper right corner, so that the title has the whole width. */
  .menu {
    position: absolute;
    top: 2px;
    right: 2px;
    display: flex;
  }

  /* Can be read on every cover. The circle is smaller than what fingers can hit. */
  .menu > :global(button) {
    border: 4px solid transparent;
    background: rgb(15 9 13 / 0.62) padding-box;
    color: #fff;
    --focus: var(--accent);
  }

  @media (hover: hover) {
    .menu > :global(button:hover:enabled) {
      background: rgb(15 9 13 / 0.85) padding-box;
    }
  }

  .play span:not(.current),
  .play :global(button) {
    background: var(--knob);
    color: var(--on-knob);
    box-shadow: 0 2px 8px rgb(0 0 0 / 0.35);
  }

  .play :global(button) {
    pointer-events: auto;
    --focus: var(--accent);
  }

  @media (hover: hover) {
    .play :global(button:hover:enabled) {
      background: var(--accent);
      color: var(--on-accent);
    }
  }
</style>
