<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { resource } from '$lib/resource.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import FolderContents from './FolderContents.svelte';
  import FolderRow from './FolderRow.svelte';
  import LibraryEmpty from './LibraryEmpty.svelte';
  import LibraryTabs from './LibraryTabs.svelte';
  import PlayButtons from './PlayButtons.svelte';

  // Nobody has so many music folders that this needs pages.
  const roots = resource(
    async () => (await call(api.GET('/api/v1/library/folders', { params: { query: { limit: 1000 } } }))).items,
  );
  // With a single music folder, a list of one would only be in the way.
  const single = $derived(roots.data?.length === 1 ? roots.data[0] : undefined);
</script>

<LibraryTabs>
  {#if single?.trackCount}
    <PlayButtons item={{ kind: 'folder', id: single.id, title: single.name }} />
  {/if}
</LibraryTabs>
<Loaded resource={roots}>
  {#snippet children(folders)}
    {#if !folders.some((folder) => folder.trackCount)}
      <LibraryEmpty />
    {:else if single}
      <FolderContents id={single.id} />
    {:else}
      <ul aria-label="Music folders">
        {#each folders as folder (folder.id)}<li><FolderRow {folder} /></li>{/each}
      </ul>
    {/if}
  {/snippet}
</Loaded>

<style>
  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }
</style>
