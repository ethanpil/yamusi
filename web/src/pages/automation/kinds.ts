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
  const input = content.item?.kind === 'input' ? sourceOf(content)?.input : undefined;
  return input ? inputIcon(input) : kinds[kindOf(content)].icon;
}

/** Whether it holds songs, which end by themselves and can repeat. */
export const hasSongs = (item?: PlayItem): boolean =>
  !!item && ['track', 'album', 'artist', 'genre', 'folder', 'playlist'].includes(item.kind);

/** Whether its songs can be in another order. */
export const hasOrder = (item?: PlayItem): boolean => hasSongs(item) && item?.kind !== 'track';

/** What a receiver plays by itself: an input, or something on one, such as a station of the tuner. */
function sourceOf({ item, input: picked }: Content) {
  if (!item || !['input', 'tuner', 'preset'].includes(item.kind)) return undefined;
  const [receiverId = '', id] = item.id.split(/[.:]/);
  const receiver = house.receiver(receiverId);
  if (!receiver) return undefined;
  const inputs = receiver.zones.flatMap((zone) => zone.inputs);
  const find = (wanted?: string) => inputs.find((input) => input.id === wanted);
  if (item.kind === 'input') return { receiver, input: find(id) };
  if (item.kind === 'tuner') return { receiver, input: find('tuner') };
  // A saved preset doesn't say its input. Usually, all inputs of the network can be sent, or none.
  const network = inputs.filter((input) => input.network);
  return { receiver, input: find(picked) ?? network.find((input) => input.linkable) ?? network[0] };
}

/** The only zones that can play it, or null for all. Some inputs can't be sent to other receivers. */
export function zonesFor(content: Content | null): string[] | null {
  const source = content && sourceOf(content);
  if (!source?.input || source.input.linkable) return null;
  return source.receiver.zones.filter((zone) => zone.music).map((zone) => zone.id);
}

/** Why it can't play in these zones, or empty. The server refuses the same, unless only something else changes. */
export function misfit(content: Content | null, zoneIds: string[]): string {
  const source = content && sourceOf(content);
  if (!source?.input || !zoneIds.length) return '';
  const { receiver, input } = source;
  // A zone that can't play music isn't among those of zonesFor, but it has the inputs of its own receiver.
  const own = zoneIds.filter((id) => house.zone(id)?.receiverId === receiver.id).length;
  if (own === zoneIds.length || (own && input.linkable)) return '';
  const name = isolated(content?.item?.kind === 'input' ? input.name : (content?.title ?? ''));
  if (input.linkable) return `${name} needs a zone of ${isolated(receiver.name)}. Choose one, too.`;
  return `${name} only plays on ${isolated(receiver.name)}. Choose other zones.`;
}
