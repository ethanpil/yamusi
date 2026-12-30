<script lang="ts" module>
  /** Pixels that a MediaCard needs below its cover. */
  export const cardText = 51;
  /** The narrowest that a card gets. */
  export const cardWidth = 150;
</script>

<script lang="ts">
  // Cards for a short list. Use VirtualList with minWidth for lists that can be long.
  import type { Snippet } from 'svelte';

  interface Props {
    label: string;
    /** One li for each card. */
    children: Snippet;
  }

  let { label, children }: Props = $props();
</script>

<ul aria-label={label}>{@render children()}</ul>

<style>
  ul {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(150px, 1fr));
    gap: 18px 16px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  ul > :global(li) {
    min-width: 0;
  }
</style>
