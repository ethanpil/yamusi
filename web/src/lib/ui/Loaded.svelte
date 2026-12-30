<script lang="ts" generics="T">
  // Shows a Resource once it's here, or why it isn't.
  import type { Snippet } from 'svelte';
  import { ApiError } from '$lib/api/client';
  import type { Resource } from '$lib/resource.svelte';
  import Button from './Button.svelte';
  import EmptyState from './EmptyState.svelte';
  import PageHeader from './PageHeader.svelte';
  import Waiting from './Waiting.svelte';

  interface Props {
    resource: Resource<T>;
    /** What to say if it doesn't exist, such as "This album is gone". */
    gone?: string;
    children: Snippet<[T]>;
  }

  let { resource, gone = 'Not found', children }: Props = $props();
  const missing = $derived(resource.problem instanceof ApiError && resource.problem.status === 404);
</script>

{#if resource.data !== null && !missing}
  {@render children(resource.data)}
{:else if missing}
  <PageHeader title={gone} />
{:else if resource.problem}
  <EmptyState text={resource.problem.message}>
    <Button onclick={resource.load}>Try again</Button>
  </EmptyState>
{:else}
  <Waiting />
{/if}
