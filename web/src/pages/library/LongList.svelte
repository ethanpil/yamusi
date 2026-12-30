<script lang="ts" generics="T">
  // A VirtualList with letters to jump to, if it is long and sorted by a name.
  import type { ComponentProps } from 'svelte';
  import { api, call } from '$lib/api/client';
  import { resource } from '$lib/resource.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import LetterRail from './LetterRail.svelte';

  interface Props extends Omit<ComponentProps<typeof VirtualList<T>>, 'first'> {
    /** The list whose letters to show, and its order. */
    letters: { list: 'artists' | 'albums' | 'tracks'; sort: string };
  }

  let { letters, list, ...rest }: Props = $props();

  /** Shorter lists are quick to scroll. */
  const long = 40;
  const sorts = ['title', 'artist', 'album'] as const;

  const what = $derived(letters.list);
  const sort = $derived(sorts.find((sort) => sort === letters.sort));
  const found = resource(async () =>
    sort
      ? (await call(api.GET('/api/v1/library/letters', { params: { query: { list: what, sort } } }))).items
      : [],
  );

  let view = $state<{ show: (index: number) => void }>();
  let first = $state(0);
</script>

<div class="long">
  <div class="list"><VirtualList bind:this={view} bind:first {list} {...rest} /></div>
  {#if sort && (list.total ?? 0) >= long}
    <LetterRail letters={found.data ?? []} {first} onjump={(index) => view?.show(index)} />
  {/if}
</div>

<style>
  .long {
    display: flex;
    align-items: flex-start;
    gap: 4px;
  }

  .list {
    flex: 1;
    min-width: 0;
  }
</style>
