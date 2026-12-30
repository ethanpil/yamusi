// What schedules and scenes can start, and what comes of it.
import type { PlayItem } from '$lib/api/types';
import type { Content } from '$lib/automation.svelte';
import { isolated } from '$lib/bidi';
import { house } from '$lib/house.svelte';
import { inputIcon } from '$lib/player/inputs';
import { glyphs } from '$lib/ui/glyphs';

type Kind = PlayItem['kind'];

/** The topics that change what the content of schedules and scenes is called, and whether it still exists. */
export const contentTopics = ['library', 'playlists', 'stations', 'scenes', 'announcements'];

const kinds: Record<Kind | 'scene', { label: string; icon: string }> = {
  track: { label: 'Song', icon: glyphs.song },
  album: { label: 'Album', icon: glyphs.album },
  artist: { label: 'Artist', icon: glyphs.artist },
  genre: { label: 'Genre', icon: glyphs.genre },
  folder: { label: 'Folder', icon: glyphs.folder },
  playlist: { label: 'Playlist', icon: glyphs.queue },
  station: { label: 'Station', icon: glyphs.radio },
  input: { label: 'Input', icon: glyphs.inputs },
  tuner: { label: 'Tuner', icon: glyphs.radio },
  preset: { label: 'Preset', icon: glyphs.radio },
  announcement: { label: 'Announcement', icon: glyphs.announcement },
  scene: { label: 'Scene', icon: glyphs.scene },
};

export const kindOf = ({ item }: Content): Kind | 'scene' => item?.kind ?? 'scene';
export const labelOf = (content: Content): string => kinds[kindOf(content)].label;

export function iconOf(content: Content): string {
  const input = content.item?.kind === 'input' ? inputOf(content.item)?.input : undefined;
  return input ? inputIcon(input) : kinds[kindOf(content)].icon;
}

/** Whether it holds songs, which end by themselves and can repeat. */
export const hasSongs = (item?: PlayItem): boolean =>
  !!item && ['track', 'album', 'artist', 'genre', 'folder', 'playlist'].includes(item.kind);

/** Whether its songs can be in another order. */
export const hasOrder = (item?: PlayItem): boolean => hasSongs(item) && item?.kind !== 'track';

function inputOf(item: PlayItem) {
  const [receiverId = '', id] = item.id.split('.');
  const receiver = house.receiver(receiverId);
  const input = receiver?.zones.flatMap((zone) => zone.inputs).find((input) => input.id === id);
  return receiver && input ? { receiver, input } : undefined;
}

/** The only zones that can play it, or null for all. Some inputs can't be sent to other receivers. */
export function zonesFor(item?: PlayItem): string[] | null {
  const found = item?.kind === 'input' ? inputOf(item) : undefined;
  if (!found || found.input.linkable) return null;
  return found.receiver.zones.filter((zone) => zone.music).map((zone) => zone.id);
}

/** Why it can't play in these zones, or empty. */
export function misfit(item: PlayItem | undefined, zoneIds: string[]): string {
  const among = zonesFor(item);
  const found = item && inputOf(item);
  // A zone that can't play music isn't among them, but it has the inputs of its own receiver.
  const fits = (id: string) => among?.includes(id) || house.zone(id)?.receiverId === found?.receiver.id;
  if (!among || !found || zoneIds.every(fits)) return '';
  return `${isolated(found.input.name)} only plays on ${isolated(found.receiver.name)}. Choose other zones.`;
}
