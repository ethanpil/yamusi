<script lang="ts">
  // A part of a settings page, with a heading if it needs one.
  import type { Snippet } from 'svelte';

  let { title, children }: { title?: string; children: Snippet } = $props();
  const id = $props.id();
</script>

<section aria-labelledby={title && id}>
  {#if title}<h2 {id}>{title}</h2>{/if}
  {@render children()}
</section>

<style>
  section {
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 720px;
    margin-bottom: 28px;
  }
</style>
