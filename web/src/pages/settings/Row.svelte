<script lang="ts">
  // One thing in a list of settings. It leads to a page, does something, or holds a menu.
  import type { Snippet } from 'svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import { drawings } from './glyphs';

  interface Props {
    icon: string;
    title: string;
    detail?: string;
    /** What is wrong and how to fix it. */
    problem?: string;
    /** Where a tap leads. */
    href?: string;
    /** What a tap does instead. */
    onclick?: () => void;
    /** Buttons at the end. */
    end?: Snippet;
  }

  let { icon, title, detail, problem, href, onclick, end }: Props = $props();
</script>

{#snippet content()}
  <span class="icon"><Icon d={icon} size={26} /></span>
  <span class="text">
    <strong dir="auto">{title}</strong>
    {#if detail}<span class="detail">{detail}</span>{/if}
    {#if problem}
      <span class="problem"><Icon d={glyphs.warning} size={18} /><span>{problem}</span></span>
    {/if}
  </span>
{/snippet}

<div class="row">
  {#if href}
    <a class="main" {href}>{@render content()}<Icon d={drawings.forward} size={20} /></a>
  {:else if onclick}
    <button type="button" class="main" {onclick}>
      {@render content()}<Icon d={drawings.forward} size={20} />
    </button>
  {:else}
    <div class="main">{@render content()}</div>
  {/if}
  {@render end?.()}
</div>

<style>
  .row {
    display: flex;
    align-items: center;
    padding-right: 8px;
    border-radius: var(--radius);
    background: var(--card);
  }

  .main {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    min-height: 60px;
    margin-right: -8px;
    padding: 8px 14px;
    border: 0;
    border-radius: var(--radius);
    color: inherit;
    background: none;
    text-align: left;
    text-decoration: none;
  }

  .main :global(svg) {
    flex: none;
  }

  @media (hover: hover) {
    a.main:hover,
    button.main:hover {
      background: var(--raised);
    }
  }

  .icon {
    display: flex;
  }

  .text {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  strong,
  .detail {
    display: block;
  }

  strong {
    font-size: 17px;
    line-height: 1.2;
  }

  .detail,
  .problem {
    font-size: var(--size-s);
    line-height: 1.3;
  }

  .detail {
    color: var(--muted);
  }

  .problem {
    display: flex;
    gap: 6px;
    margin-top: 4px;
  }
</style>
