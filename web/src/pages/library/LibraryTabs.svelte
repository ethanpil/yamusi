<script lang="ts">
  // The title of the library's lists, and the way between them.
  import type { Snippet } from 'svelte';
  import { router } from '$lib/router.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import Tabs from '$lib/ui/Tabs.svelte';

  /** Controls for this list, such as its order. */
  let { children }: { children?: Snippet } = $props();

  const tabs = [
    { label: 'Albums', href: '/library/albums' },
    { label: 'Artists', href: '/library/artists' },
    { label: 'Songs', href: '/library/songs' },
    { label: 'Genres', href: '/library/genres' },
    { label: 'Folders', href: '/library/folders' },
  ];
</script>

<PageHeader title="Library" tab={tabs.find((tab) => tab.href === router.path)?.label} />
<div class="bar">
  <Tabs label="Library" {tabs} />
  {#if children}<div class="tools">{@render children()}</div>{/if}
</div>

<style>
  .bar {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    column-gap: 16px;
  }

  .tools {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: flex-end;
    gap: 12px;
    margin: 0 0 18px auto;
  }

  .tools:empty {
    display: none;
  }

  @media (max-width: 599px) {
    .tools {
      flex-wrap: nowrap;
      max-width: 100%;
      margin: -8px 0 18px;
    }
  }

  /* Too narrow for one row. */
  @media (max-width: 359px) {
    .tools {
      flex-wrap: wrap;
    }
  }
</style>
