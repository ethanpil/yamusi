<script lang="ts">
  // The songs of one stream, also the played ones above the current one.
  import { onMount, tick, untrack } from 'svelte';
  import { actions } from '$lib/actions.svelte';
  import type { QueueInfo, Stream } from '$lib/api/types';
  import { count, facts, length } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { live } from '$lib/live.svelte';
  import { playlists } from '$lib/playlists.svelte';
  import { questions } from '$lib/questions.svelte';
  import { router } from '$lib/router.svelte';
  import OrderButton from '$lib/player/OrderButton.svelte';
  import type { SongEntry } from '$lib/sorting/movable.svelte';
  import SortableSongs from '$lib/sorting/SortableSongs.svelte';
  import Button from '$lib/ui/Button.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import type { MenuItem } from '$lib/ui/Menu.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import { songHeight } from '$lib/ui/SongRow.svelte';
  import { queueOf } from './queueList.svelte';

  /** The page shows this component anew for another stream. */
  let { stream }: { stream: Stream } = $props();

  const none: QueueInfo = { length: 0, index: 0, version: 0, shuffle: false, repeat: 'off' };
  const queue = $derived(stream.queue ?? none);
  /** How long the music goes on. Empty if it never ends, or while the server doesn't know it yet. */
  const left = $derived.by(() => {
    if (queue.repeat !== 'off' || queue.restDuration === undefined) return '';
    const seconds = queue.restDuration + (stream.now.duration ?? 0) - house.position(stream);
    return seconds > 0 ? `${length(seconds)} left` : '';
  });
  const list = untrack(() => queueOf(stream));

  let songs = $state<SortableSongs>();
  let box = $state<HTMLElement>();
  let away = $state<'up' | 'down' | null>(null);

  const index = $derived(list.current(queue));
  const shownIndex = $derived(songs?.shown(index) ?? index);

  // The live state tells about a change a moment before the rows are here, so the mark waits.
  let marked = '';
  const currentId = $derived.by(() => {
    const row = list.at(index);
    if (row && Math.max(row.version, list.version) >= queue.version) marked = row.id;
    return marked;
  });

  // On its own, because a new state arrives for every change in the house, also during a drag.
  const version = $derived(queue.version);
  $effect(() => {
    void version;
    untrack(() => list.follow(version));
  });

  onMount(() => {
    if (list.total !== null) list.reload();
    const stop = live.onChanged(['library', 'favorites'], () => list.reload());
    const page = box?.closest('main');
    page?.addEventListener('scroll', look, { passive: true });
    return () => {
      stop();
      page?.removeEventListener('scroll', look);
    };
  });

  // Opens at the current song. Back returns to where the person was.
  let opened = false;
  $effect(() => {
    if (list.total === null || opened) return;
    opened = true;
    requestAnimationFrame(() => {
      if (router.scrolled === 0) show(false);
      look();
    });
  });
  $effect(() => {
    void shownIndex;
    void tick().then(look);
  });

  /** Where the current song is on the page, in pixels from the top of the screen. */
  function place() {
    const page = box?.closest('main');
    if (!box || !page) return null;
    const view = page.getBoundingClientRect();
    const top = box.getBoundingClientRect().top + shownIndex * songHeight;
    return { page, top: top - view.top, height: view.height };
  }

  /** Scrolls to the current song, unless it's in the upper part of the screen already. */
  function show(always: boolean) {
    const at = place();
    if (!at || (!always && at.top < at.height * 0.6)) return;
    at.page.scrollTop += at.top - at.height * 0.3;
  }

  function look() {
    const at = place();
    if (!at || !list.total) away = null;
    else if (at.top + songHeight <= 0) away = 'up';
    else away = at.top >= at.height ? 'down' : null;
  }

  function playNext(row: SongEntry, at: number): MenuItem[] {
    if (row.id === currentId) return [];
    const target = (from: number) => (from <= index ? index : index + 1);
    return [{ label: 'Play next', run: () => void songs?.send(row, at, target) }];
  }

  async function clear() {
    const asked = stream; // Something else can play in the zones by the time of the answer.
    const answer = await questions.ask({
      title: 'Clear the queue?',
      body: 'Only the current song stays.',
      options: [{ id: 'clear', label: 'Clear queue' }],
    });
    if (answer) await actions.clearQueue(asked);
  }
</script>

<PageHeader title="Queue" detail={facts(queue.from, count(queue.length, 'song'), left)}>
  {#snippet actions()}
    <div class="order">
      <OrderButton kind="shuffle" {stream} {queue} />
      <OrderButton kind="repeat" {stream} {queue} />
    </div>
    <Button disabled={!queue.length} onclick={() => playlists.saveQueue(stream)}>
      Save as playlist
    </Button>
    <Button disabled={queue.length < 2} onclick={clear}>Clear queue</Button>
  {/snippet}
</PageHeader>

<div bind:this={box}>
  <SortableSongs
    bind:this={songs}
    {list}
    label="Queue"
    {version}
    current={{ id: currentId, index }}
    first={playNext}
    removal="Remove from queue"
    onplay={(row) => void actions.jump(row)}
    onmove={(row, before) => actions.moveInQueue(stream, row.id, before)}
    onremove={(row) => void actions.removeFromQueue(stream, [row.id])}
  />
</div>

{#if away && !songs?.busy()}
  <div class="jump">
    <button type="button" onclick={() => show(true)}>
      <span class={away}><Icon d={glyphs.down} size={18} stroke={2.4} /></span>
      Current song
    </button>
  </div>
{/if}

<style>
  /* The icons line up with the title, not their round buttons. */
  .order {
    display: flex;
    gap: 4px;
    margin-left: -10px;
  }

  .jump {
    position: sticky;
    bottom: -20px; /* Within the padding of the page. */
    display: flex;
    justify-content: center;
    height: 0;
    pointer-events: none;
  }

  .jump button {
    position: absolute;
    bottom: 12px;
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: var(--tap);
    padding: 0 18px;
    border: 0;
    border-radius: 22px;
    color: var(--on-invert);
    background: var(--invert);
    font-weight: var(--bold);
    box-shadow: 0 4px 16px rgb(0 0 0 / 0.35);
    pointer-events: auto;
  }

  .jump span {
    display: flex;
  }

  .up {
    transform: rotate(180deg);
  }
</style>
