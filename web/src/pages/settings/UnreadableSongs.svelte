<script lang="ts">
  // The files in the music folders that yamusi couldn't read, and why.
  import { api, call } from '$lib/api/client';
  import { clock } from '$lib/clock.svelte';
  import { count } from '$lib/format';
  import { paged } from '$lib/paged.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import Line from '$lib/ui/Line.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import ScanStatus from './ScanStatus.svelte';
  import Section from './Section.svelte';
  import { placeOf, whyUnread } from './unreadable';

  const list = paged('unreadable', (query) =>
    call(api.GET('/api/v1/library/unreadable', { params: { query } })),
  );
</script>

<PageHeader
  title="Unreadable songs"
  detail={list.total ? count(list.total, 'song') : ''}
  back={{ label: 'Music folders', href: '/settings/folders' }}
/>

{#if list.total}
  <Section>
    <ScanStatus action="Try again" start={() => call(api.POST('/api/v1/library/unreadable/retry'))} />
  </Section>
{/if}
<VirtualList {list} label="Unreadable songs" rowHeight={76}>
  {#snippet item(song)}
    <div class="song">
      {#if song}
        <Icon d={glyphs.song} size={24} />
        <div class="text">
          <strong class="clip" dir="auto" title={song.name}>{song.name}</strong>
          <span class="detail" title={placeOf(song)}><Line text={placeOf(song)} /></span>
          <span class="detail"><Line text={whyUnread(song, clock.now)} /></span>
        </div>
      {/if}
    </div>
  {/snippet}
  {#snippet empty()}<EmptyState text="No unreadable songs" />{/snippet}
</VirtualList>

<style>
  .song {
    display: flex;
    align-items: center;
    gap: 14px;
    height: 76px;
  }

  .song :global(svg) {
    flex: none;
  }

  .text {
    flex: 1;
    min-width: 0;
    line-height: 1.3;
  }

  strong,
  .detail {
    display: block;
  }

  .detail {
    color: var(--muted);
    font-size: var(--size-s);
  }
</style>
