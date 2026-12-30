<script lang="ts">
  import Cover from './Cover.svelte';
  import { solids } from './glyphs';
  import IconButton from './IconButton.svelte';

  interface Props {
    href: string;
    title: string;
    /** The second line, such as the artist. */
    detail?: string;
    art?: string;
    /** For people. */
    round?: boolean;
    /** Adds a play button to the cover. */
    onplay?: () => void;
  }

  let { href, title, detail = '', art, round, onplay }: Props = $props();
</script>

<!-- The height is fixed for long lists: the cover, and cardText from CardGrid. -->
<article class="card">
  <Cover src={art} name={title} {round} pixels={220} />
  <a {href} class="clip" {title}>{title}</a>
  <span class="clip detail">{detail}</span>
  {#if onplay}
    <div class="play">
      <IconButton label={`Play ${title}`} icon={solids.play} solid size={18} onclick={onplay} />
    </div>
  {/if}
</article>

<style>
  .card {
    position: relative;
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  a {
    margin-top: 9px;
    color: inherit;
    font-weight: var(--bold);
    line-height: 22px;
    text-decoration: none;
  }

  /* The whole card is the link. */
  a::after {
    content: '';
    position: absolute;
    inset: 0;
    border-radius: var(--radius-s);
  }

  a:focus-visible {
    outline: none;
  }

  a:focus-visible::after {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }

  @media (hover: hover) {
    .card:hover a {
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

  .play :global(button) {
    background: var(--knob);
    color: var(--on-knob);
    box-shadow: 0 2px 8px rgb(0 0 0 / 0.35);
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
