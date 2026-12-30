<script lang="ts">
  // What a search found, in the scopes that are on the screen.
  import type { Snippet } from 'svelte';
  import { actions } from '$lib/actions.svelte';
  import type { FoundInput, SearchResult } from '$lib/api/types';
  import { automation } from '$lib/automation.svelte';
  import { clock } from '$lib/clock.svelte';
  import { facts } from '$lib/format';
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
    /** Shows everything that is in the result, and not only the first songs. */
    all: boolean;
    /** More is on its way. */
    loading: boolean;
    onexpand: () => void;
  }

  let { result, shown, elsewhere, all, loading, onexpand }: Props = $props();

  /** Few songs come first, so that artists and albums are on the screen of a phone, too. */
  const few = 4;
  const { artists, albums, tracks, playlists, stations, inputs, scenes, schedules, announcements } = $derived(result);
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

  function isPlaying({ id, receiverId }: FoundInput): boolean {
    const receiver = house.receiver(receiverId);
    return !!receiver && isOn(receiver, { id });
  }
</script>

{#if elsewhere && alone && alone !== 'library'}<header><h2>{scopeNames[alone]}</h2></header>{/if}
{#if shown.includes('library') && tracks.length}
  <section>
    <header>
      <h2>Songs</h2>
      {#if !all && result.counts.tracks.total > few}
        <Button busy={loading} onclick={onexpand}>{result.counts.tracks.total > most ? 'Show more' : 'Show all'}</Button>
      {/if}
    </header>
    <ul aria-label="Songs">
      {#each all ? tracks : tracks.slice(0, few) as track (track.id)}
        <li><SongRow {track} detail={facts(track.artist, track.album)} /></li>
      {/each}
    </ul>
    {#if all && result.counts.tracks.total > tracks.length}
      {@render rest(tracks.length, countText(result, 'tracks'))}
    {/if}
  </section>
{/if}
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
    {#if !all && result.counts.tracks.total <= few}{@render more()}{/if}
  {:else if all}
    {@render rest(most, countIn(result, alone))}
  {:else}
    {@render more()}
  {/if}
{/if}

{#snippet more()}
  <p class="end"><Button busy={loading} onclick={onexpand}>Show more</Button></p>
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
