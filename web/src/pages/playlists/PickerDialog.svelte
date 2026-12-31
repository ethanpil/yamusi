<script lang="ts">
  // Asks which playlist to put something into, or how to name a new one.
  import type { Playlist } from '$lib/api/types';
  import { count } from '$lib/format';
  import { maxName, type Playlists } from '$lib/playlists.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Cover from '$lib/ui/Cover.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import Modal from '$lib/ui/Modal.svelte';
  import SearchField from '$lib/ui/SearchField.svelte';
  import NameDialog from './NameDialog.svelte';

  let { playlists }: { playlists: Playlists } = $props();

  /** More than these don't fit on a screen, so there is a field to find one. */
  const few = 8;
  /** The keyboard of a phone would hide half of the list, so the field gets the focus only elsewhere. */
  const canType = matchMedia('(hover: hover)').matches;
  const { asking } = $derived(playlists);
  const among = $derived(asking?.among ?? []);
  let naming = $state(false);
  let words = $state('');
  let chosen = $state('');

  const shown = $derived.by(() => {
    const wanted = words.trim().toLowerCase();
    return among.filter(({ name }) => name.toLowerCase().includes(wanted));
  });

  $effect(() => {
    if (asking) return;
    naming = false;
    words = '';
    chosen = '';
  });

  async function choose(playlist: Playlist) {
    if (chosen) return;
    chosen = playlist.id;
    await playlists.choose(playlist);
    if (chosen === playlist.id) chosen = ''; // After Cancel, the list is still there.
  }
</script>

{#snippet name(onclose: () => void)}
  <NameDialog
    title="New playlist"
    value={asking?.name}
    action={asking?.songs.items ? 'Create and add' : asking?.songs.streamId ? 'Save playlist' : 'Create playlist'}
    onsave={(name) => playlists.save(name)}
    {onclose}
  />
{/snippet}

{#if asking && !among.length}
  {@render name(() => playlists.close())}
{:else if asking}
  <Modal label="Add to playlist" onclose={() => playlists.close()} class={`picker${among.length > few ? ' long' : ''}`}>
    <!-- svelte-ignore a11y_autofocus (a dialog must have the focus somewhere) -->
    <h2 tabindex="-1" autofocus={!canType}>Add to playlist</h2>
    {#if among.length > few}
      <div class="find">
        <SearchField
          label="Search playlists"
          value={words}
          maxlength={maxName}
          onchange={(text) => (words = text)}
        />
      </div>
    {/if}
    <ul aria-label="Playlists">
      <li>
        <button type="button" onclick={() => (naming = true)}>
          <span class="lead new"><Icon d={glyphs.plus} size={24} stroke={2.2} /></span>
          <strong>New playlist</strong>
        </button>
      </li>
      {#each shown as playlist (playlist.id)}
        <li>
          <button type="button" onclick={() => choose(playlist)}>
            <span class="lead"><Cover src={playlist.artUrls} name={playlist.name} pixels={44} /></span>
            <span class="text">
              <strong class="clip" dir="auto">{playlist.name}</strong>
              <span class="clip muted" dir="auto">{count(playlist.trackCount, 'song')}</span>
            </span>
            {#if chosen === playlist.id}<Icon d={glyphs.check} size={22} stroke={2.4} />{/if}
          </button>
        </li>
      {/each}
    </ul>
    <div class="actions">
      <Button variant="plain" onclick={() => playlists.close()}>Cancel</Button>
    </div>
  </Modal>
  {#if naming}{@render name(() => (naming = false))}{/if}
{/if}

<style>
  :global(dialog.picker) {
    width: calc(100% - 32px);
    max-width: 400px;
    max-height: calc(100dvh - 32px);
    border: 1px solid var(--line);
    border-radius: var(--radius-l);
  }

  /* It keeps its height while someone searches. */
  :global(dialog.picker.long) {
    height: 680px;
  }

  :global(dialog.picker.long > .content) {
    height: 100%;
  }

  h2 {
    padding: 18px 18px 10px;
    font-size: 21px;
  }

  h2:focus {
    outline: none;
  }

  .find {
    padding: 0 18px;
  }

  ul {
    flex: 1 1 auto;
    min-height: 0;
    margin: 0;
    padding: 0 10px;
    overflow-y: auto;
    list-style: none;
  }

  button {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    min-height: 60px;
    padding: 0 8px;
    border: 0;
    border-radius: 12px;
    background: none;
    text-align: left;
  }

  li button:focus-visible {
    outline-offset: -3px;
  }

  @media (hover: hover) {
    li button:hover {
      background: var(--card);
    }
  }

  .lead {
    flex: none;
    width: 44px;
  }

  .new {
    display: grid;
    place-items: center;
    height: 44px;
    border-radius: var(--radius-s);
    background: var(--raised);
  }

  .text {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-width: 0;
    line-height: 1.3;
  }

  .text .muted {
    font-size: var(--size-s);
  }

  .actions {
    display: flex;
    flex-direction: column;
    padding: 8px 18px 12px;
  }
</style>
