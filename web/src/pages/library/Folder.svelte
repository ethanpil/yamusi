<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { count } from '$lib/format';
  import { resource } from '$lib/resource.svelte';
  import type { Params } from '$lib/router.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import FolderContents from './FolderContents.svelte';
  import PlayButtons from './PlayButtons.svelte';

  let { params }: { params: Params } = $props();

  const detail = resource(() =>
    call(api.GET('/api/v1/library/folders/{id}', { params: { path: { id: params.id ?? '' } } })),
  );
</script>

<Loaded resource={detail} gone="This folder is gone">
  {#snippet children({ folder, parents })}
    <nav aria-label="Path">
      <ol>
        <li><a href="/library/folders">Folders</a></li>
        {#each parents as parent (parent.id)}
          <li><a href={`/folders/${parent.id}`} dir="auto">{parent.name}</a></li>
        {/each}
      </ol>
    </nav>
    <PageHeader title={folder.name} detail={count(folder.trackCount, 'song')}>
      {#snippet actions()}
        {#if folder.trackCount}
          <PlayButtons item={{ kind: 'folder', id: folder.id, title: folder.name }} />
        {/if}
      {/snippet}
    </PageHeader>
    <FolderContents id={folder.id} />
  {/snippet}
</Loaded>

<style>
  ol {
    display: flex;
    flex-wrap: wrap;
    margin: -8px 0 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    align-items: center;
    min-width: 0;
    color: var(--muted);
  }

  li:not(:last-child)::after {
    content: '/' / '';
    padding: 0 8px;
  }

  a {
    display: flex;
    align-items: center;
    min-width: var(--tap);
    min-height: var(--tap);
    color: inherit;
    font-weight: var(--bold);
    text-decoration: none;
    overflow-wrap: anywhere;
  }

  @media (hover: hover) {
    a:hover {
      text-decoration: underline;
    }
  }
</style>
