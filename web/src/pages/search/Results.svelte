<script lang="ts">
  // What a search found, in the scopes that are on the screen.
  import type { Snippet } from 'svelte';
  import { actions } from '$lib/actions.svelte';
  import type { FoundFolder, FoundInput, Genre, SearchResult, Track } from '$lib/api/types';
  import { automation } from '$lib/automation.svelte';
  import { clock } from '$lib/clock.svelte';
  import { count, facts } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { inputIcon, isOn } from '$lib/player/inputs';
  import Tile from '$lib/player/Tile.svelte';
  import Tiles from '$lib/player/Tiles.svelte';
  import { clockAt, offsetOf } from '$lib/times';
  import Button from '$lib/ui/Button.svelte';
  import CardGrid from '$lib/ui/CardGrid.svelte';
  import SongRow from '$lib/ui/SongRow.svelte';
  import AnnouncementRow from '../announcements/AnnouncementRow.svelte';
  import Entry from '../automation/Entry.svelte';
  import { iconOf } from '../automation/kinds';
  import List from '../automation/List.svelte';
  import { contentOf } from '../automation/plan';
  import AlbumCard from '../library/AlbumCard.svelte';
  import ArtistCard from '../library/ArtistCard.svelte';
  import CollectionRow from '../library/CollectionRow.svelte';
  import FolderRow from '../library/FolderRow.svelte';
  import Shelf from '../library/Shelf.svelte';
  import PlaylistCard from '../playlists/PlaylistCard.svelte';
  import StationCard from '../radio/StationCard.svelte';
  import SceneTile from '../scenes/SceneTile.svelte';
  import { whatText, whenText } from '../schedules/order';
  import { most } from './finder.svelte';
  import { countIn, countText, isCut, scopeNames, type Scope } from './scopes';

  interface Props {
    result: SearchResult;
    shown: Scope[];
    /** They aren't what the field says, so each needs its name. */
    elsewhere: boolean;
    /** The result has as much as the server allows. */
    all: boolean;
    /** The lists of rows that show everything that is in the result, and not only the first ones. */
    open: string[];
    /** The list of which more is on its way. */
    loading: string | undefined;
    onexpand: (list?: string) => void;
  }

  let { result, shown, elsewhere, all, open, loading, onexpand }: Props = $props();

  /** Few songs come first, so that artists and albums are on the screen of a phone, too. */
  const few = 4;
  const lists = ['tracks', 'genres', 'folders'] as const;
  const { artists, albums, tracks, genres, folders, playlists, stations, inputs, scenes, schedules, announcements } = $derived(result);
  /** The only scope. */
  const alone = $derived(shown.length === 1 ? shown[0] : undefined);
  const now = $derived(clockAt(clock.now, offsetOf(result.now)));

  /** These have small rows, and come below the covers. */
  const small: Scope[] = ['scenes', 'schedules', 'announcements', 'inputs'];

  const plain = (name: string) => name.toLowerCase().replaceAll(' ', '');
  /** Its receiver, if others have an input of that name, too. */
  const receiverOf = ({ name, receiverId, receiverName }: FoundInput) =>
    inputs.some((other) => other.receiverId !== receiverId && plain(other.name) === plain(name))
      ? receiverName
      : undefined;

  /** The folder around it, if others have the same name, such as "CD 1". */
  const parentOf = ({ id, name, parentName }: FoundFolder) =>
    folders.some((other) => other.id !== id && plain(other.name) === plain(name)) ? parentName : undefined;

  function isPlaying({ id, receiverId }: FoundInput): boolean {
    const receiver = house.receiver(receiverId);
    return !!receiver && isOn(receiver, { id });
  }
</script>

{#if elsewhere && alone && alone !== 'library'}<header><h2>{scopeNames[alone]}</h2></header>{/if}
{#if shown.includes('library')}{@render rows('Songs', 'tracks', tracks, songRow)}{/if}
<div class="shelves">
  {#if shown.includes('library')}
    {@render shelf('Artists', artists.length, artistCards)}
    {@render shelf('Albums', albums.length, albumCards)}
  {/if}
  {#if shown.includes('playlists') && !alone}{@render shelf('Playlists', playlists.length, playlistCards)}{/if}
  {#if shown.includes('radio') && !alone}{@render shelf('Radio', stations.length, stationCards)}{/if}
</div>
{#if alone === 'playlists'}
  <section><CardGrid label="Playlists">{@render playlistCards()}</CardGrid></section>
{:else if alone === 'radio'}
  <section><CardGrid label="Radio">{@render stationCards()}</CardGrid></section>
{/if}
{#if shown.includes('library')}
  {@render rows('Genres', 'genres', genres, genreRow)}
  {@render rows('Folders', 'folders', folders, folderRow)}
{/if}
{#each shown.filter((one) => small.includes(one)) as one (one)}
  <section>
    {#if !alone}<header><h2>{scopeNames[one]}</h2></header>{/if}
    {#if one === 'scenes'}
      <ul class="scenes" aria-label="Scenes">
        {#each scenes as scene (scene.id)}<li><SceneTile {scene} /></li>{/each}
      </ul>
    {:else if one === 'schedules'}
      <List label="Schedules">
        {#each schedules as schedule (schedule.id)}
          <li>
            <Entry
              icon={iconOf(contentOf(schedule))}
              title={schedule.name}
              lines={[facts(whenText(schedule, now), !schedule.enabled && 'Off'), whatText(schedule)]}
              problem={schedule.missing ? 'What it plays was deleted' : undefined}
              quiet={!schedule.enabled && !schedule.running}
              onclick={() => automation.editSchedule(schedule)}
            />
          </li>
        {/each}
      </List>
    {:else if one === 'announcements'}
      <List label="Announcements">
        {#each announcements as announcement (announcement.id)}<li><AnnouncementRow {announcement} /></li>{/each}
      </List>
    {:else}
      <Tiles label="Inputs">
        {#each inputs as input (`${input.receiverId}/${input.id}`)}
          <li>
            <Tile
              icon={inputIcon(input)}
              title={input.name}
              detail={receiverOf(input)}
              on={isPlaying(input)}
              onclick={() => void actions.input(input, input.receiverId)}
            />
          </li>
        {/each}
      </Tiles>
    {/if}
  </section>
{/each}
{#if alone && isCut(result, alone)}
  {#if alone === 'library'}
    {#if !all && lists.every((list) => result.counts[list].total <= few)}{@render more()}{/if}
  {:else if all}
    {@render rest(most, countIn(result, alone))}
  {:else}
    {@render more()}
  {/if}
{/if}

{#snippet rows<T extends { id: string }>(title: string, list: (typeof lists)[number], items: T[], row: Snippet<[T]>)}
  {const { total } = $derived(result.counts[list])}
  {const whole = $derived(open.includes(list))}
  {#if items.length}
    <section>
      <header>
        <h2>{title}</h2>
        {#if !whole && total > few}
          <Button
            aria-label={`${total > most ? 'Show more' : 'Show all'} ${title.toLowerCase()}`}
            busy={loading === list}
            onclick={() => onexpand(list)}>{total > most ? 'Show more' : 'Show all'}</Button
          >
        {/if}
      </header>
      <ul aria-label={title} data-list={list}>
        {#each whole ? items : items.slice(0, few) as item (item.id)}<li>{@render row(item)}</li>{/each}
      </ul>
      {#if whole && total > items.length}{@render rest(items.length, countText(result, list))}{/if}
    </section>
  {/if}
{/snippet}

{#snippet songRow(track: Track)}<SongRow {track} detail={facts(track.artist, track.album)} />{/snippet}

{#snippet genreRow({ id, name, trackCount }: Genre)}
  <CollectionRow item={{ kind: 'genre', id, title: name }} href={`/genres/${id}`} detail={count(trackCount, 'song')} />
{/snippet}

{#snippet folderRow(folder: FoundFolder)}<FolderRow {folder} within={parentOf(folder)} />{/snippet}

{#snippet more()}
  <p class="end"><Button busy={loading === ''} onclick={() => onexpand()}>Show more</Button></p>
{/snippet}

{#snippet rest(here: number, count: string)}
  <p class="end muted">First {here} of {count}</p>
{/snippet}

{#snippet shelf(title: string, size: number, cards: Snippet)}
  {#if size}
    <!-- As wide as its cards, so that short ones stand side by side. -->
    <div class="shelf" style:--cards={size}><Shelf {title}>{@render cards()}</Shelf></div>
  {/if}
{/snippet}

{#snippet artistCards()}
  {#each artists as artist (artist.id)}<li><ArtistCard {artist} /></li>{/each}
{/snippet}

{#snippet albumCards()}
  {#each albums as album (album.id)}<li><AlbumCard {album} /></li>{/each}
{/snippet}

{#snippet playlistCards()}
  {#each playlists as playlist (playlist.id)}<li><PlaylistCard {playlist} /></li>{/each}
{/snippet}

{#snippet stationCards()}
  {#each stations as station (station.id)}<li><StationCard {station} /></li>{/each}
{/snippet}

<style>
  section,
  .shelf :global(section) {
    margin-bottom: 14px;
  }

  ul {
    margin: 0 0 8px;
    padding: 0;
    list-style: none;
  }

  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    min-height: var(--tap);
    margin-bottom: 6px;
  }

  .shelves {
    display: flex;
    flex-wrap: wrap;
    column-gap: 16px;
  }

  .shelf {
    flex: 0 1 calc(var(--cards) * 176px - 16px);
    min-width: 0;
    max-width: 100%;
  }

  /* Otherwise, the row would cover a part of the one beside it. */
  .shelf :global(ul) {
    margin: 0 -8px;
    padding: 6px 8px;
    scroll-padding: 0 8px;
  }

  @media (max-width: 999px) {
    .shelves {
      column-gap: 14px;
    }

    .shelf {
      flex-basis: calc(var(--cards) * 158px - 14px);
    }
  }

  .scenes {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(156px, 1fr));
    gap: 10px;
  }

  .end {
    margin: 12px 0 18px;
  }
</style>
