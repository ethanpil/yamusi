<script lang="ts">
  import Cover from '$lib/ui/Cover.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import Line from '$lib/ui/Line.svelte';
  import type { Row } from './rows';

  let { row, onclick }: { row: Row; onclick: () => void } = $props();
</script>

<button type="button" {onclick}>
  <span class="lead">
    {#if row.icon}
      <span class="icon"><Icon d={row.icon} size={24} /></span>
    {:else}
      <Cover src={row.art} name={row.title} round={row.round} pixels={44} />
    {/if}
  </span>
  <span class="text">
    <strong class="clip" dir="auto">{row.title}</strong>
    {#if row.detail}<span class="detail"><Line text={row.detail} /></span>{/if}
  </span>
  {#if row.open}<Icon d={glyphs.forward} size={18} />{/if}
</button>

<style>
  /* As high as rowHeight. */
  button {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    height: 60px;
    padding: 0 8px;
    border: 0;
    border-radius: 12px;
    background: none;
    text-align: left;
  }

  button:focus-visible {
    outline-offset: -3px;
  }

  @media (hover: hover) {
    button:hover {
      background: var(--card);
    }
  }

  button > :global(svg) {
    flex: none;
  }

  .lead {
    flex: none;
    width: 44px;
  }

  .icon {
    display: grid;
    place-items: center;
    height: 44px;
    border-radius: var(--radius-s);
    background: var(--raised);
  }

  .text {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-width: 0;
    line-height: 1.3;
  }

  .detail {
    color: var(--muted);
    font-size: var(--size-s);
  }
</style>
