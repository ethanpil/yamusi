<script lang="ts">
  // Why something is disabled that needs a Resource, if it didn't load. For whole pages, there is Loaded.
  import type { Resource } from '$lib/resource.svelte';
  import Button from './Button.svelte';

  let { resource }: { resource: Resource<unknown> } = $props();
</script>

{#if resource.problem && resource.data === null}
  <div>
    <p role="alert">{resource.problem.message}</p>
    <Button onclick={resource.load}>Try again</Button>
  </div>
{/if}

<style>
  div {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 8px;
  }

  p {
    color: var(--danger);
  }
</style>
