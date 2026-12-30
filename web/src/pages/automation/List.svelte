<script lang="ts">
  import type { Snippet } from 'svelte';

  interface Props {
    label: string;
    /** One li for each Entry. */
    children: Snippet;
  }

  let { label, children }: Props = $props();
</script>

<ul aria-label={label}>{@render children()}</ul>

<style>
  ul {
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 720px;
    margin: 0;
    padding: 0;
    list-style: none;
  }
</style>
