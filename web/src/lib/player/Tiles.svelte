<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    label: string;
    /** One li for each Tile. */
    children: Snippet;
  }

  let { label, children }: Props = $props();
</script>

<ul aria-label={label}>{@render children()}</ul>

<style>
  ul {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(156px, 1fr));
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
</style>
