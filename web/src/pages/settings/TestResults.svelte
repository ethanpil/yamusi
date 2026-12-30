<script lang="ts">
  import type { TestResult } from '$lib/api/types';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import { drawings } from './glyphs';
  import Section from './Section.svelte';
  import { byReceiver } from './testing';

  let { results }: { results: TestResult[] } = $props();

  const outcomes = {
    passed: { word: 'Passed', icon: glyphs.check },
    failed: { word: 'Failed', icon: glyphs.warning },
    skipped: { word: 'Skipped', icon: drawings.skipped },
  };
</script>

{#each byReceiver(results) as group (group.receiver)}
  <Section title={group.receiver}>
    <ul>
      {#each group.results as { test, outcome, detail }, i (i)}
        <li class={outcome}>
          <Icon d={outcomes[outcome].icon} size={20} />
          <span class="test">
            {test}
            <!-- What passed has only details for experts. The report has them. -->
            {#if detail && outcome !== 'passed'}<span class="detail">{detail}</span>{/if}
          </span>
          <span class="outcome">{outcomes[outcome].word}</span>
        </li>
      {/each}
    </ul>
  </Section>
{/each}

<style>
  ul {
    margin: 0;
    padding: 6px 14px;
    border-radius: var(--radius);
    background: var(--card);
    list-style: none;
  }

  li {
    display: flex;
    gap: 10px;
    padding: 7px 0;
  }

  li :global(svg) {
    flex: none;
    margin-top: 1px;
  }

  .test {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .detail {
    display: block;
    color: var(--muted);
    font-size: var(--size-s);
    line-height: 1.3;
  }

  /* The report has them after a colon. */
  .detail::first-letter {
    text-transform: uppercase;
  }

  .outcome {
    font-size: var(--size-s);
    line-height: 22px;
  }

  .skipped > :global(svg),
  .skipped .outcome {
    color: var(--muted);
  }

  .failed > :global(svg),
  .failed .outcome {
    color: var(--danger);
    font-weight: var(--bold);
  }
</style>
