<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { facts } from '$lib/format';
  import { live } from '$lib/live.svelte';
  import { router } from '$lib/router.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import IconButton from '$lib/ui/IconButton.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import SongRow from '$lib/ui/SongRow.svelte';
  import AlbumCard from '../library/AlbumCard.svelte';
  import ArtistCard from '../library/ArtistCard.svelte';
  import Shelf from '../library/Shelf.svelte';
  import { finder } from './finder.svelte';

  /** As long as the server allows. An address can hold more. */
  const maxLength = 200;
  const text = $derived((router.query.get('q') ?? '').slice(0, maxLength));
  const result = $derived(finder.result);
  /** Few songs come first, so that artists and albums are on the screen of a phone, too. */
  const few = 4;
  let allOf = $state('');
  const all = $derived(allOf !== '' && allOf === text);

  let field = $state<HTMLInputElement>();
  let results = $state<HTMLElement>();

  $effect(() => finder.find(text));
  $effect(() => live.onChanged(['library', 'favorites'], () => void finder.load()));

  onMount(() => {
    // After the frame has moved the focus to the new page. Back shows the results instead, which
    // the keyboard of a phone would hide.
    const frame = requestAnimationFrame(() => {
      if (!text) field?.focus();
    });
    return () => {
      cancelAnimationFrame(frame);
      finder.leave();
    };
  });

  function search(words: string) {
    router.go(words ? `/search?q=${encodeURIComponent(words)}` : '/search', { replace: true });
  }

  /** Shows every song that was found, and goes on with the first new one. */
  async function showAll() {
    allOf = text;
    await tick();
    hits()[few]?.focus();
  }

  function clear() {
    search('');
    field?.focus();
  }

  /** The main button or link of each result. */
  function hits(): HTMLElement[] {
    const items = results?.querySelectorAll<HTMLElement>('li') ?? [];
    return [...items].flatMap((li) => li.querySelector<HTMLElement>('a, button:enabled') ?? []);
  }

  function fieldKey(event: KeyboardEvent) {
    if (event.isComposing) return; // The key belongs to an input method, such as for Japanese.
    if (event.key === 'Escape' && text) {
      event.preventDefault();
      clear();
    } else if (event.key === 'ArrowDown' || event.key === 'Enter') {
      event.preventDefault();
      const first = hits()[0];
      if (first) first.focus();
      else if (event.key === 'Enter') field?.blur(); // Hides the keyboard of a phone.
    }
  }

  function resultKey(event: KeyboardEvent) {
    const from = event.target as HTMLElement;
    if (event.defaultPrevented) return; // A menu used the key.
    const steps: Record<string, number> = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 };
    const step = steps[event.key];
    if (event.key === 'Escape') {
      event.preventDefault();
      field?.focus();
    } else if (step) {
      const all = hits();
      const at = all.findIndex((hit) => hit.closest('li')?.contains(from));
      if (at < 0) return;
      event.preventDefault();
      if (at + step < 0) field?.focus();
      else all[at + step]?.focus();
    }
  }
</script>

<PageHeader title="Search" />
<div class="field" role="search">
  <Icon d={glyphs.search} size={22} stroke={2.2} />
  <input
    bind:this={field}
    type="text"
    inputmode="search"
    enterkeyhint="search"
    aria-label="Search"
    maxlength={maxLength}
    autocomplete="off"
    autocapitalize="off"
    spellcheck="false"
    value={text}
    oninput={(event) => search(event.currentTarget.value)}
    onkeydown={fieldKey}
  />
  {#if text}<IconButton label="Clear" icon={glyphs.close} size={18} onclick={clear} />{/if}
</div>

<div role="status">
  {#if finder.problem}
    <EmptyState text={finder.problem}><Button onclick={finder.load}>Try again</Button></EmptyState>
  {:else if finder.empty}
    <EmptyState text="No matches" />
  {/if}
</div>
{#if result && !finder.empty}
  <!-- svelte-ignore a11y_no_static_element_interactions (only moves between the links in it) -->
  <div bind:this={results} onkeydown={resultKey}>
    {#if result.tracks.length}
      <h2>Songs</h2>
      <ul aria-label="Songs">
        {#each all ? result.tracks : result.tracks.slice(0, few) as track (track.id)}
          <li><SongRow {track} detail={facts(track.artist, track.album)} /></li>
        {/each}
      </ul>
      {#if !all && result.tracks.length > few}
        <Button onclick={showAll}>Show all</Button>
      {/if}
    {/if}
    {#if result.artists.length}
      <Shelf title="Artists">
        {#each result.artists as artist (artist.id)}<li><ArtistCard {artist} /></li>{/each}
      </Shelf>
    {/if}
    {#if result.albums.length}
      <Shelf title="Albums">
        {#each result.albums as album (album.id)}<li><AlbumCard {album} /></li>{/each}
      </Shelf>
    {/if}
  </div>
{/if}

<style>
  .field {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 52px;
    margin-bottom: 14px;
    padding: 0 4px 0 16px;
    border: 1.5px solid var(--line);
    border-radius: 26px;
    background: var(--card);
  }

  .field:focus-within {
    outline: 3px solid var(--focus);
    outline-offset: 1px;
  }

  .field > :global(svg) {
    flex: none;
  }

  input {
    flex: 1;
    min-width: 0;
    height: 100%;
    padding: 0;
    border: 0;
    outline: none;
    background: none;
    font-size: 17px;
  }

  h2 {
    margin-bottom: 6px;
  }

  ul {
    margin: 0 0 8px;
    padding: 0;
    list-style: none;
  }
</style>
