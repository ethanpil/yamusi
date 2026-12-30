<script lang="ts">
  // One line of text that ends in "…" if there's no room, such as "Paper Moons · Blue Harbor". Each fact keeps
  // its own direction, so that names in Hebrew or Arabic lose their end and not their start.
  import { factsIn, separator } from '$lib/format';

  let { text }: { text: string } = $props();

  const parts = $derived(factsIn(text));
</script>

{#if parts.length > 1}
  <span class="parts">
    {#each parts as part, i (i)}
      {#if i}<span class="between">{separator}</span>{/if}<span class="clip" dir="auto">{part}</span>
    {/each}
  </span>
{:else}
  <span class="clip" dir="auto">{parts[0]}</span>
{/if}

<style>
  .clip {
    display: block;
  }

  .parts {
    display: flex;
    min-width: 0;
  }

  /* The first fact keeps its room as long as the others have some to give. */
  .between ~ .clip {
    flex-shrink: 1000;
    min-width: 3em;
  }

  .between {
    flex: none;
    white-space: pre;
  }
</style>
