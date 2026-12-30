<script lang="ts">
  import { house } from '$lib/house.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import Tabs from '$lib/ui/Tabs.svelte';
  import { tunersOf } from './tuners';

  /** The title of the browser tab. */
  let { tab }: { tab: string } = $props();

  const tabs = $derived([
    { label: 'My stations', href: '/radio' },
    { label: 'Find stations', href: '/radio/search' },
    // Not only that of the selected zones, or the tab would come and go.
    ...(tunersOf(house.receivers).length ? [{ label: 'Tuner', href: '/radio/tuner' }] : []),
  ]);
</script>

<PageHeader title="Radio" {tab} />
<Tabs label="Radio" {tabs} />
