<script lang="ts" module>
  /** The height of a row in pixels, for VirtualList. */
  export const songHeight = 60;

  /** The usual first entries in the menu of a song. */
  export function queueSong(track: Track): MenuItem[] {
    return [
      { label: 'Play next', run: () => void actions.queueSong(track, 'next') },
      { label: 'Add to queue', run: () => void actions.queueSong(track, 'end') },
    ];
  }
</script>

<script lang="ts">
  import Line from './Line.svelte';
  import { isolated } from '$lib/bidi';
  import { actions, type Context } from '$lib/actions.svelte';
  import type { Track } from '$lib/api/types';
  import { clockTime, spokenTime } from '$lib/format';
  import { player } from '$lib/player.svelte';
  import { playlists } from '$lib/playlists.svelte';
  import { router } from '$lib/router.svelte';
  import Cover from './Cover.svelte';
  import FavoriteButton from './FavoriteButton.svelte';
  import { solids } from './glyphs';
  import Icon from './Icon.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';

  interface Props {
    /** Undefined while it loads. */
    track: Track | undefined;
    /** What plays after the song: its album, unless you say otherwise. */
    context?: Context;
    /** What a tap does instead of playing the song with its context. */
    onplay?: () => void;
    /** Shown in front, such as the number on the album. Without one, the cover is shown. */
    number?: number | string;
    /** The second line. The artist by default. Empty for none. */
    detail?: string;
    /** Marks the current song. By default, the one that the selected zones hear. */
    current?: boolean;
    /** The first entries of the menu, instead of "Play next" and "Add to queue". */
    first?: MenuItem[];
    /** More entries for the menu, below the usual ones. */
    more?: MenuItem[];
  }

  let { track, context, onplay, number, detail, current, first, more = [] }: Props = $props();

  const second = $derived(detail ?? track?.artist);
  const now = $derived(current ?? (!!track && player.stream?.now.trackId === track.id));

  function play() {
    if (!track) return;
    if (onplay) onplay();
    else void actions.playSong(track, context);
  }

  const items = $derived(track ? menu(track) : []);

  /** Holds the song, because another one can get this row while the menu is open. */
  function menu(track: Track): MenuItem[] {
    const { albumId, artistId, folderId, missing } = track;
    const link = (label: string, path: string) =>
      router.path === path ? [] : [{ label, run: () => router.go(path) }];
    const favorite = actions.isFavorite(track);
    return [
      ...(first ?? (missing ? [] : queueSong(track))),
      ...(missing
        ? []
        : [
            {
              label: 'Add to playlist',
              run: () => void playlists.add({ kind: 'track', id: track.id, title: track.title }),
            },
          ]),
      ...(albumId ? link('Go to album', `/albums/${albumId}`) : []),
      ...(artistId ? link('Go to artist', `/artists/${artistId}`) : []),
      ...(folderId ? link('Go to folder', `/folders/${folderId}`) : []),
      {
        label: favorite ? 'Remove from favorites' : 'Add to favorites',
        run: () => void actions.favorite(track, !favorite),
      },
      ...more,
    ];
  }
</script>

{#if track}
  <div class={['song', { now, missing: track.missing }]}>
    <button
      type="button"
      class="main"
      disabled={track.missing}
      aria-current={now || undefined}
      onclick={play}
    >
      <span class={['lead', { number: number !== undefined }]}>
        {#if number === undefined}
          <Cover src={track.artUrl} name={track.album || track.title} pixels={44} />
        {:else if now}
          <Icon d={solids.play} solid size={16} />
        {:else}
          {number}
        {/if}
      </span>
      <span class="text">
        <strong class="clip" dir="auto">{track.title}</strong>
        {#if track.missing}
          <span class="clip detail">File not found</span>
        {:else if second}
          <span class="detail"><Line text={second} /></span>
        {/if}
      </span>
      <span class="time">
        <span aria-hidden="true">{clockTime(track.duration)}</span>
        <span class="visually-hidden">{spokenTime(track.duration)}</span>
      </span>
    </button>
    <span class="heart"><FavoriteButton {track} /></span>
    <Menu slim label={`More for ${isolated(track.title)}`} {items} />
  </div>
{:else}
  <div class="song"></div>
{/if}

<style>
  .song {
    display: flex;
    align-items: center;
    height: 60px;
    margin: 0 -8px; /* So that covers line up with the page. */
    border-radius: 12px;
  }

  @media (hover: hover) {
    .song:hover {
      background: var(--card);
    }
  }

  .main {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    height: 100%;
    padding: 0 8px;
    border: 0;
    border-radius: 12px;
    background: none;
    text-align: left;
  }

  .lead {
    flex: none;
    display: grid;
    width: 44px;
  }

  .number {
    place-items: center;
    width: 28px;
    color: var(--muted);
    font-variant-numeric: tabular-nums;
  }

  .text {
    flex: 1;
    display: flex;
    flex-direction: column;
    min-width: 0;
    line-height: 1.3;
  }

  .detail {
    color: var(--muted);
    font-size: var(--size-s);
  }

  .now strong,
  .now .number {
    color: var(--accent-text);
  }

  .time {
    flex: none;
    color: var(--muted);
    font-size: var(--size-s);
    font-variant-numeric: tabular-nums;
  }

  /* Not what says why, which would be too pale to read. */
  .missing .lead,
  .missing strong {
    opacity: 0.7;
  }

  /* Phones have it in the menu. */
  @media (max-width: 599px) {
    .heart {
      display: none;
    }
  }
</style>
