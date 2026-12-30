<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { playlists } from '$lib/playlists.svelte';
  import { resource } from '$lib/resource.svelte';
  import Button from '$lib/ui/Button.svelte';
  import CardGrid from '$lib/ui/CardGrid.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import ImportButton from './ImportButton.svelte';
  import PlaylistCard from './PlaylistCard.svelte';

  const list = resource(() => call(api.GET('/api/v1/playlists')), ['playlists', 'library', 'favorites']);
</script>

<PageHeader title="Playlists">
  {#snippet actions()}
    <Button variant="primary" onclick={() => playlists.create()}>New playlist</Button>
    <ImportButton />
  {/snippet}
</PageHeader>
<Loaded resource={list}>
  {#snippet children({ items })}
    <CardGrid label="Playlists">
      {#each items as playlist (playlist.id)}<li><PlaylistCard {playlist} /></li>{/each}
    </CardGrid>
  {/snippet}
</Loaded>
