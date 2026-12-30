<script lang="ts">
  // Links to pages that belong together.
  import { router } from '$lib/router.svelte';

  interface Props {
    label: string;
    tabs: { label: string; href: string }[];
  }

  let { label, tabs }: Props = $props();

  // Tabs can differ in the query only, such as /artists/42 and /artists/42?show=songs.
  const current = $derived(
    tabs.find((tab) => tab.href === router.path + router.search) ??
      tabs.find((tab) => tab.href === router.path),
  );
</script>

<nav aria-label={label}>
  {#each tabs as tab (tab.href)}
    <a href={tab.href} aria-current={tab === current ? 'page' : undefined}>{tab.label}</a>
  {/each}
</nav>

<style>
  nav {
    display: flex;
    gap: clamp(0px, 1vw, 4px);
    margin: 0 -6px 18px;
    overflow-x: auto;
    scrollbar-width: none;
  }

  a {
    flex: none;
    display: flex;
    align-items: center;
    min-height: var(--tap);
    padding: 0 clamp(8px, 2.6vw, 14px);
    border-radius: 22px;
    color: inherit;
    font-size: 15px;
    font-weight: var(--bold);
    text-decoration: none;
  }

  @media (hover: hover) {
    a:hover {
      background: var(--card);
    }
  }

  a[aria-current] {
    background: var(--raised);
  }

  a:focus-visible {
    outline-offset: -3px;
  }
</style>
