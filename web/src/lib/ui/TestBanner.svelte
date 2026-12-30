<script lang="ts">
  // Says on every page that receivers are tested, because nobody can control the zones meanwhile.
  import type { TestState } from '$lib/api/types';
  import { testPage } from '$lib/receiverTest';
  import { glyphs } from './glyphs';
  import Icon from './Icon.svelte';

  let { test, path }: { test?: TestState; path: string } = $props();
</script>

<div role="status">
  {#if test && path !== testPage}
    <p>
      <Icon d={glyphs.sound} size={20} />
      <span>{test.asks ? 'The receiver test has a question.' : 'A receiver test is running.'}</span>
      <a href={testPage}>{test.asks ? 'Answer' : 'Show test'}</a>
    </p>
  {/if}
</div>

<style>
  p {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: env(safe-area-inset-top) 12px 0;
    background: var(--accent);
    color: var(--on-accent);
    font-weight: var(--bold);
  }

  p :global(svg) {
    flex: none;
  }

  a {
    flex: none;
    display: flex;
    align-items: center;
    min-height: var(--tap);
    padding: 0 6px;
    color: inherit;
  }

  a:focus-visible {
    outline-color: currentColor;
    outline-offset: -4px;
  }
</style>
