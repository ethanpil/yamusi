<script lang="ts">
  import { isolated } from '$lib/bidi';
  import { untrack } from 'svelte';
  import { actions } from '$lib/actions.svelte';
  import { api, call } from '$lib/api/client';
  import type { Playlist, Track } from '$lib/api/types';
  import { count, facts, length } from '$lib/format';
  import { live } from '$lib/live.svelte';
  import { mounted } from '$lib/mounted';
  import { questions } from '$lib/questions.svelte';
  import { resource } from '$lib/resource.svelte';
  import { router } from '$lib/router.svelte';
  import type { SongEntry } from '$lib/sorting/movable.svelte';
  import SortableSongs from '$lib/sorting/SortableSongs.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import Menu, { type MenuItem } from '$lib/ui/Menu.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import SongRow, { queueSong, songHeight } from '$lib/ui/SongRow.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import PlayButtons from '../library/PlayButtons.svelte';
  import { entriesOf } from './entries.svelte';
  import NameDialog from './NameDialog.svelte';

  /** The page shows this component anew for another playlist. */
  let { id }: { id: string } = $props();

  const topics = ['playlists', 'library', 'favorites'];
  const params = untrack(() => ({ path: { id } }));
  const detail = resource(() => call(api.GET('/api/v1/playlists/{id}', { params })), topics);
  const list = untrack(() => entriesOf(id));
  $effect(() => live.onChanged(topics, () => list.reload()));

  let renaming = $state(false);
  const here = mounted();

  const describe = (track: Track) => facts(track.artist, track.album);

  function play(row: SongEntry) {
    void actions.play({ kind: 'playlist', id, startEntryId: row.id, title: row.track.title });
  }

  /** Sends a change of this playlist, and returns whether it worked. */
  async function send(request: () => Promise<unknown>): Promise<boolean> {
    try {
      await request();
      return true;
    } catch (error) {
      toasts.error(error);
      return false;
    }
  }

  const move = ({ id: entry }: SongEntry, before?: string) =>
    send(() =>
      call(api.POST('/api/v1/playlists/{id}/move', { params, body: { entryIds: [entry], before } })),
    );

  const remove = ({ id: entry }: SongEntry) =>
    void send(() =>
      call(api.POST('/api/v1/playlists/{id}/remove', { params, body: { entryIds: [entry] } })),
    );

  async function rename(name: string) {
    await call(api.PATCH('/api/v1/playlists/{id}', { params, body: { name } }));
    await detail.load();
  }

  function duplicate() {
    void send(async () => {
      const copy = await call(api.POST('/api/v1/playlists/{id}/duplicate', { params, body: {} }));
      const open = () => router.go(`/playlists/${copy.id}`);
      if (here()) open();
      else toasts.show(`${isolated(copy.name)} created`, { action: { label: 'Open', run: open } });
    });
  }

  function download() {
    const link = document.createElement('a');
    link.href = `/api/v1/playlists/${encodeURIComponent(id)}/export`;
    link.download = '';
    link.click();
  }

  async function removeMissing({ missingCount }: Playlist) {
    const answer = await questions.ask({
      title: `Remove ${count(missingCount, 'missing song')}?`,
      body: "This can't be undone.",
      options: [{ id: 'remove', label: 'Remove songs' }],
    });
    if (!answer) return;
    await send(() => call(api.POST('/api/v1/playlists/{id}/remove-missing', { params })));
  }

  async function destroy({ name }: Playlist) {
    const answer = await questions.ask({
      title: `Delete ${isolated(name)}?`,
      body: "The songs stay in your library. This can't be undone.",
      options: [{ id: 'delete', label: 'Delete playlist' }],
    });
    if (!answer) return;
    const done = await send(() => call(api.DELETE('/api/v1/playlists/{id}', { params })));
    if (!done) return;
    toasts.show(`${isolated(name)} deleted`);
    if (here()) router.go('/playlists', { replace: true });
  }

  function more(playlist: Playlist): MenuItem[] {
    const { automatic, missingCount, trackCount } = playlist;
    const own = (...items: MenuItem[]) => (automatic ? [] : items);
    return [
      ...own({ label: 'Rename', run: () => (renaming = true) }),
      { label: 'Duplicate', run: duplicate },
      ...(trackCount ? [{ label: 'Export', run: download }] : []),
      ...(missingCount
        ? own({ label: 'Remove missing songs', run: () => void removeMissing(playlist) })
        : []),
      ...own({ label: 'Delete playlist', run: () => void destroy(playlist), danger: true }),
    ];
  }
</script>

{#snippet empty()}
  <EmptyState text="No songs yet">
    <Button onclick={() => router.go('/library')}>Choose music</Button>
  </EmptyState>
{/snippet}

<Loaded resource={detail} gone="This playlist is gone">
  {#snippet children(playlist)}
    <PageHeader
      title={playlist.name}
      detail={facts(
        count(playlist.trackCount, 'song'),
        playlist.duration > 0 && length(playlist.duration),
        playlist.missingCount > 0 && `${playlist.missingCount.toLocaleString('en-US')} missing`,
      )}
      back={{ label: 'Playlists', href: '/playlists' }}
      cover={{ src: playlist.artUrls }}
    >
      {#snippet actions()}
        {#if playlist.trackCount}
          <PlayButtons item={{ kind: 'playlist', id, title: playlist.name }} more={more(playlist)} />
        {:else}
          <Menu label={`More for ${isolated(playlist.name)}`} items={more(playlist)} />
        {/if}
      {/snippet}
    </PageHeader>
    {#if playlist.automatic}
      <VirtualList {list} label="Songs" rowHeight={songHeight} {empty}>
        {#snippet item(row)}
          <SongRow track={row?.track} detail={row && describe(row.track)} onplay={() => row && play(row)} />
        {/snippet}
      </VirtualList>
    {:else}
      <SortableSongs
        {list}
        label="Songs"
        detail={describe}
        first={({ track }) => (track.missing ? [] : queueSong(track))}
        removal="Remove from playlist"
        onplay={play}
        onmove={move}
        onremove={remove}
        {empty}
      />
    {/if}
    {#if renaming}
      <NameDialog
        title="Rename playlist"
        value={playlist.name}
        action="Save name"
        onsave={rename}
        onclose={() => (renaming = false)}
      />
    {/if}
  {/snippet}
</Loaded>
