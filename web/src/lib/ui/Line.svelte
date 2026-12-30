<script lang="ts">
  // One line of text that ends in "…" if there's no room, such as "Paper Moons · Blue Harbor". Each fact keeps
  // its own direction, so that names in Hebrew or Arabic lose their end and not their start.
  import { direction } from '$lib/bidi';
  import { factsIn, separator } from '$lib/format';

  interface Props {
    text: string;
    /** What stands between the facts. */
    between?: string;
  }

  let { text, between = separator }: Props = $props();

  const parts = $derived(factsIn(text, between));
</script>

{#if parts.length > 1}
  <span class="parts">
    {#each parts as part, i (i)}
      {#if i}<span class="between">{between}</span>{/if}<span class="clip" dir={direction(part)}>{part}</span>
    {/each}
  </span>
{:else}
  <span class="clip" dir={direction(text)}>{parts[0]}</span>
{/if}

<style>
  .clip {
    display: block;
  }

  .parts {
    display: flex;
    min-width: 0;
  }

  /* The first fact keeps its room as long as the others have some to give. With a smaller factor it loses a part of a
     pixel, and with it a whole letter. */
  .between ~ .clip {
    flex-shrink: 1000000;
    min-width: 3em;
  }

  .between {
    flex: none;
    white-space: pre;
  }
</style>
