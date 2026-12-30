<script lang="ts">
  // The one place to pick what a schedule or a scene starts. People look around, or search everything.
  import { onMount, tick, untrack } from 'svelte';
  import type { Content } from '$lib/automation.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';
  import Modal from '$lib/ui/Modal.svelte';
  import SearchField from '$lib/ui/SearchField.svelte';
  import VirtualList from '$lib/ui/VirtualList.svelte';
  import { Finder } from '../search/finder.svelte';
  import PickRow from './PickRow.svelte';
  import {
    albumRow,
    artistRow,
    dialRows,
    loadAnnouncements,
    loadInputs,
    loadScenes,
    places,
    playlistRow,
    songRow,
    stationRow,
    type Dial,
    type Place,
    type Row,
  } from './rows';

  interface Props {
    /** Offers scenes and announcements, too. */
    all?: boolean;
    onpick: (content: Content) => void;
    onclose: () => void;
  }

  let { all = false, onpick, onclose }: Props = $props();

  const rowHeight = 60;
  /** So many of each kind come first, so that the others are in view, too. */
  const few = 4;

  const inputs = loadInputs();
  const start = untrack(() => places(all, async () => (await inputs).rows));
  /** The open places, each inside of the one before, and how far each was scrolled. */
  let trail = $state.raw<{ place: Place; from: number }[]>([]);
  const here = $derived(trail.at(-1)?.place);

  let words = $state('');
  const text = $derived(words.trim());
  const finder = new Finder();
  let expanded = $state<string[]>([]);
  /** What the library search doesn't know. */
  let others = $state.raw<{ title: string; rows: Row[] }[]>([]);
  let dials = $state.raw<Dial[]>([]);
  let body = $state<HTMLElement>();
  let heading = $state<HTMLElement>();

  onMount(() => {
    void inputs.then((found) => {
      dials = found.dials;
      others = [...others, { title: 'Inputs and presets', rows: found.rows }];
    });
    if (all) {
      // Without them, search finds less, and their own places say why.
      void loadScenes().then((rows) => (others = [...others, { title: 'Scenes', rows }]), () => {});
      void loadAnnouncements().then(
        (rows) => (others = [...others, { title: 'Announcements', rows }]),
        () => {},
      );
    }
  });

  const found = $derived.by(() => {
    if (!text) return [];
    const { result } = finder;
    const wanted = text.toLowerCase();
    const other = (title: string) =>
      others
        .find((list) => list.title === title)
        ?.rows.filter((row) => row.title.toLowerCase().includes(wanted)) ?? [];
    const inputs = other('Inputs and presets');
    // A preset without a name is called like its frequency.
    const typed = dialRows(text, dials).filter(
      (row) => !inputs.some(({ title, detail }) => title === row.title && detail === row.detail),
    );
    return [
      { title: 'Playlists', rows: result?.playlists.map(playlistRow) ?? [] },
      { title: 'Stations', rows: result?.stations.map(stationRow) ?? [] },
      { title: 'Scenes', rows: other('Scenes') },
      { title: 'Announcements', rows: other('Announcements') },
      { title: 'Inputs and presets', rows: [...typed, ...inputs] },
      { title: 'Artists', rows: result?.artists.map(artistRow) ?? [] },
      { title: 'Albums', rows: result?.albums.map(albumRow) ?? [] },
      { title: 'Songs', rows: result?.tracks.map(songRow) ?? [] },
    ].filter((section) => section.rows.length);
  });

  function search(next: string) {
    words = next;
    expanded = [];
    finder.find(next);
    if (body) body.scrollTop = 0;
  }

  function choose(row: Row) {
    if (row.open) {
      trail = [...trail, { place: row.open(), from: body?.scrollTop ?? 0 }];
      void arrive(0);
    } else if (row.pick) onpick(row.pick);
  }

  function back() {
    const from = trail.at(-1)?.from ?? 0;
    trail = trail.slice(0, -1);
    void arrive(from);
  }

  /** The row or button that had the focus is gone, so keyboards go on from the title. */
  async function arrive(top: number) {
    await tick();
    heading?.focus({ preventScroll: true });
    if (body) body.scrollTop = top;
  }

  async function expand(title: string, event: MouseEvent) {
    const list = (event.currentTarget as HTMLElement).previousElementSibling;
    expanded = [...expanded, title];
    await tick();
    list?.children[few]?.querySelector('button')?.focus();
  }

  const title = $derived(!text && here ? here.title : 'Choose what to play');
  const nothing = $derived(here && here.lists.every((list) => list.total === 0));
</script>

{#snippet rows(items: Row[], label: string)}
  <ul aria-label={label}>
    {#each items as row (row.key)}<li><PickRow {row} onclick={() => choose(row)} /></li>{/each}
  </ul>
{/snippet}

<Modal label="Choose what to play" {onclose} class="content-picker">
  <header>
    {#if here && !text}<IconButton label="Back" icon={glyphs.back} onclick={back} />{/if}
    <!-- svelte-ignore a11y_autofocus (a dialog must have the focus somewhere) -->
    <h2 tabindex="-1" autofocus dir="auto" class="clip" bind:this={heading}>{title}</h2>
  </header>
  <div class="find"><SearchField label="Search" value={words} onchange={search} /></div>
  <!-- svelte-ignore a11y_no_noninteractive_tabindex (keyboards must reach it to scroll) -->
  <div class="body" bind:this={body} tabindex={-1}>
    {#if text}
      {#each found as section (section.title)}
        <h3>{section.title}</h3>
        {@render rows(
          expanded.includes(section.title) ? section.rows : section.rows.slice(0, few),
          section.title,
        )}
        {#if section.rows.length > few && !expanded.includes(section.title)}
          <Button
            aria-label={`Show all ${section.title.toLowerCase()}`}
            onclick={(event) => expand(section.title, event)}>Show all</Button
          >
        {/if}
      {/each}
      <div role="status">
        {#if finder.problem}
          <EmptyState text={finder.problem}><Button onclick={finder.load}>Try again</Button></EmptyState>
        {:else if finder.result && !found.length}
          <EmptyState text="No matches" />
        {/if}
      </div>
    {:else if here}
      {#key here}
        {#if here.whole && !nothing}{@render rows([here.whole], 'Everything')}{/if}
        {#each here.lists as list, i (i)}
          <VirtualList {list} label={here.title} {rowHeight}>
            {#snippet item(row)}
              {#if row}<PickRow {row} onclick={() => choose(row)} />{/if}
            {/snippet}
          </VirtualList>
        {/each}
        {#if nothing}<EmptyState text={here.empty} />{/if}
      {/key}
    {:else}
      {@render rows(start, 'Places')}
    {/if}
  </div>
  <div class="actions"><Button variant="plain" onclick={onclose}>Cancel</Button></div>
</Modal>

<style>
  /* It keeps its height while someone looks around. */
  :global(dialog.content-picker) {
    width: calc(100% - 32px);
    max-width: 460px;
    height: 820px;
    max-height: calc(100dvh - 32px);
    border: 1px solid var(--line);
    border-radius: var(--radius-l);
  }

  :global(dialog.content-picker > .content) {
    height: 100%;
  }

  header {
    display: flex;
    align-items: center;
    min-height: 60px;
    padding: 10px 18px 4px;
  }

  header :global(.icon-button) {
    margin-left: -10px;
  }

  h2 {
    font-size: 21px;
  }

  h2:focus {
    outline: none;
  }

  .find {
    padding: 0 18px;
  }

  .body {
    flex: 1 1 auto;
    min-height: 0;
    padding: 0 10px;
    overflow-y: auto;
  }

  h3 {
    padding: 8px 8px 4px;
    font-size: 18px;
    font-weight: var(--heavy);
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .body > :global(.button) {
    margin: 4px 8px 10px;
  }

  .actions {
    display: flex;
    flex-direction: column;
    padding: 8px 18px 12px;
  }

  @media (max-width: 599px) {
    :global(dialog.content-picker) {
      height: calc(100dvh - 32px);
    }
  }
</style>
