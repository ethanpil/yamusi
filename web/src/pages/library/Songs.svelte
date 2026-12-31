<script lang="ts">
  import { api, call } from '$lib/api/client';
  import { facts } from '$lib/format';
  import { paged } from '$lib/paged.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Menu from '$lib/ui/Menu.svelte';
  import SongRow, { songHeight } from '$lib/ui/SongRow.svelte';
  import { allSongs, itemMenu, play, shuffle } from './collections';
  import LibraryEmpty from './LibraryEmpty.svelte';
  import LibraryTabs from './LibraryTabs.svelte';
  import LongList from './LongList.svelte';
  import SortPicker from './SortPicker.svelte';
  import { songSort } from './sorts.svelte';

  const sort = $derived(songSort.key);
  /** Plays in the order on the screen. */
  const all = $derived({ ...allSongs, sort });
  const list = $derived.by(() => {
    const by = sort;
    return paged(
      `songs/${by}`,
      (query) => call(api.GET('/api/v1/library/tracks', { params: { query: { ...query, sort: by } } })),
      ['library', 'favorites'],
    );
  });
</script>

<LibraryTabs>
  {#if list.total}
    <Button onclick={() => shuffle(allSongs)}>Shuffle</Button>
    <Menu label="More for all songs" items={itemMenu(all, [{ label: 'Play', run: () => play(all) }])} />
  {/if}
  {#if list.total !== 0}<SortPicker sort={songSort} />{/if}
</LibraryTabs>
<LongList {list} letters={{ list: 'tracks', sort }} label="Songs" rowHeight={songHeight}>
  {#snippet item(track)}
    <SongRow {track} detail={track && facts(track.artist, track.album)} />
  {/snippet}
  {#snippet empty()}<LibraryEmpty />{/snippet}
</LongList>
