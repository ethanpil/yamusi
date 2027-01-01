<script lang="ts">
  // A schedule or a scene in its list. A tap opens it.
  import type { Snippet } from 'svelte';
  import { plain } from '$lib/bidi';
  import { separator } from '$lib/format';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';

  interface Props {
    icon?: string;
    title: string;
    /** Facts, each on a line of its own. */
    lines: string[];
    /** The latest news, such as "Playing until 08:00". */
    news?: string;
    problem?: string;
    /** It does nothing at the moment. */
    quiet?: boolean;
    onclick: () => void;
    /** Buttons at the end. */
    end?: Snippet;
  }

  let { icon, title, lines, news, problem, quiet = false, onclick, end }: Props = $props();
</script>

<div class={['entry', { quiet }]}>
  <button type="button" {onclick}>
    {#if icon}<Icon d={icon} size={28} />{/if}
    <span class="text">
      <strong dir="auto">{title}</strong>
      {#each lines as line, i (i)}
        <!-- It wraps, because the end of a line can be a time or a zone. -->
        <span class="line">
          {#each line.split(separator) as fact, j (j)}<span class="fact"
              ><span class="dot">{j ? separator : ''}</span><bdi>{plain(fact)}</bdi></span
            >{/each}
        </span>
      {/each}
      {#if news}<span class="news">{news}</span>{/if}
      {#if problem}
        <span class="problem"><Icon d={glyphs.warning} size={18} /><span>{problem}</span></span>
      {/if}
    </span>
  </button>
  {#if end}<div class="end">{@render end()}</div>{/if}
</div>

<style>
  .entry {
    display: flex;
    align-items: center;
    border-radius: var(--radius);
    background: var(--card);
  }

  button {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 14px;
    min-width: 0;
    min-height: 68px;
    padding: 10px 14px;
    border: 0;
    border-radius: var(--radius);
    background: none;
    text-align: left;
  }

  button:focus-visible {
    outline-offset: -3px;
  }

  @media (hover: hover) {
    button:hover {
      background: var(--raised);
    }
  }

  button :global(svg) {
    flex: none;
  }

  .text {
    flex: 1;
    min-width: 0;
  }

  strong {
    display: block;
    font-size: 17px;
    line-height: 1.25;
    overflow-wrap: anywhere;
  }

  .line,
  .news,
  .problem {
    display: block;
    font-size: var(--size-s);
    line-height: 1.4;
    overflow-wrap: anywhere;
  }

  /* Each fact has a dot before it. Those at the start of a line are cut off. */
  .line {
    margin-left: -12px;
    clip-path: inset(0 0 0 12px);
  }

  .fact {
    display: inline-block;
    position: relative;
    padding-left: 12px;
  }

  .dot {
    position: absolute;
    left: 0;
    width: 12px;
    text-align: center;
  }

  .line,
  .quiet strong {
    color: var(--muted);
  }

  .news {
    color: var(--accent-text);
    font-weight: var(--bold);
  }

  .problem {
    display: flex;
    gap: 6px;
  }

  .end {
    flex: none;
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 0 8px 0 4px;
  }
</style>
