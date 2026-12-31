// What the picker lists: places to look in, and things to pick.
import { api, call } from '$lib/api/client';
import type {
  Album,
  Announcement,
  Artist,
  Folder,
  FoundFolder,
  FoundInput,
  Genre,
  PageOf,
  Playlist,
  Scene,
  Station,
  Track,
} from '$lib/api/types';
import type { Content } from '$lib/automation.svelte';
import { clockTime, count, facts } from '$lib/format';
import { house } from '$lib/house.svelte';
import { iconPath } from '$lib/icons';
import { Paged } from '$lib/paged.svelte';
import { inputIcon } from '$lib/player/inputs';
import { parseFrequency, tunedTo, type BandRange } from '$lib/player/tuner';
import { newest } from '$lib/playlists.svelte';
import { glyphs } from '$lib/ui/glyphs';

export interface Row {
  key: string;
  title: string;
  detail?: string;
  art?: string | string[];
  round?: boolean;
  /** A drawing instead of a cover. */
  icon?: string;
  /** What it stands for, or the place that it opens. */
  pick?: Content;
  open?: () => Place;
}

/** A page of the picker. */
export interface Place {
  title: string;
  /** Picks the whole place. */
  whole?: Row;
  lists: Paged<Row>[];
  /** What to say if there is nothing in it. */
  empty: string;
}

type Range = { offset: number; limit: number };
type Kind = NonNullable<Content['item']>['kind'];

/** What people pick, with the key of its row. */
const thing = (kind: Kind, id: string, title: string) => ({
  key: `${kind}:${id}`,
  title,
  pick: { item: { kind, id }, title },
});

const paged = <T>(load: (range: Range) => Promise<PageOf<T>>, row: (item: T) => Row) =>
  new Paged<Row>(async (range) => {
    const { items, total } = await load(range);
    return { items: items.map(row), total };
  });

/** For what comes in one piece. */
function whole(load: () => Promise<Row[]>): Paged<Row> {
  let all: Promise<Row[]> | undefined;
  return new Paged<Row>(async ({ offset, limit }) => {
    all ??= load();
    try {
      const rows = await all;
      return { items: rows.slice(offset, offset + limit), total: rows.length };
    } catch (error) {
      all = undefined; // For the next try.
      throw error;
    }
  });
}

export const songRow = ({ id, title, artist, album, artUrl }: Track): Row => ({
  ...thing('track', id, title),
  detail: facts(artist, album),
  art: artUrl,
});

export const albumRow = ({ id, title, artist, artUrl }: Album): Row => ({
  ...thing('album', id, title),
  detail: artist,
  art: artUrl,
});

export const artistRow = ({ id, name, trackCount, artUrl }: Artist): Row => ({
  ...thing('artist', id, name),
  detail: count(trackCount, 'song'),
  art: artUrl,
  round: true,
});

export const playlistRow = ({ id, name, trackCount, artUrls }: Playlist): Row => ({
  ...thing('playlist', id, name),
  detail: count(trackCount, 'song'),
  art: artUrls,
});

export const stationRow = ({ id, name, artUrl }: Station): Row => ({
  ...thing('station', id, name),
  art: artUrl,
});

export const genreRow = ({ id, name, trackCount }: Genre): Row => ({
  ...thing('genre', id, name),
  detail: count(trackCount, 'song'),
  icon: glyphs.genre,
});

const folderRow = (folder: Folder): Row => ({
  key: `folder:${folder.id}`,
  title: folder.name,
  detail: count(folder.trackCount, 'song'),
  icon: glyphs.folder,
  open: () => folderPlace(folder),
});

/** One that a search found. It stands for the folder and doesn't open it. */
export const foundFolderRow = ({ id, name, parentName, trackCount }: FoundFolder): Row => ({
  ...thing('folder', id, name),
  detail: facts(parentName, count(trackCount, 'song')),
  icon: glyphs.folder,
});

export const sceneRow = ({ id, name, icon, itemName }: Scene): Row => ({
  key: `scene:${id}`,
  title: name,
  detail: itemName,
  icon: iconPath(icon),
  pick: { sceneId: id, title: name },
});

export const announcementRow = ({ id, name = '', duration }: Announcement): Row => ({
  ...thing('announcement', id, name),
  detail: clockTime(duration),
  icon: glyphs.announcement,
});

function folderPlace({ id, name, trackCount }: Folder): Place {
  const path = { id };
  return {
    title: name,
    whole: {
      ...thing('folder', id, name),
      title: 'Everything in here',
      detail: count(trackCount, 'song'),
      icon: glyphs.folder,
    },
    lists: [
      paged(
        (query) => call(api.GET('/api/v1/library/folders/{id}/folders', { params: { path, query } })),
        folderRow,
      ),
      paged(
        (query) => call(api.GET('/api/v1/library/folders/{id}/tracks', { params: { path, query } })),
        songRow,
      ),
    ],
    empty: 'No songs here',
  };
}

async function loadPlaylists(): Promise<Row[]> {
  const items = (await call(api.GET('/api/v1/playlists'))).items.filter((list) => list.trackCount);
  const [own, automatic] = [items.filter((list) => !list.automatic), items.filter((list) => list.automatic)];
  return [...own.sort(newest), ...automatic].map(playlistRow);
}

const loadScenes = async (): Promise<Row[]> =>
  (await call(api.GET('/api/v1/scenes'))).items.map(sceneRow);

const loadAnnouncements = async (): Promise<Row[]> =>
  (await call(api.GET('/api/v1/announcements'))).items.map(announcementRow);

/** A tuner that can play any frequency. */
export interface Dial {
  receiverId: string;
  bands: BandRange[];
}

/** Yamusi's own music. */
const own = 'server';

const reachable = () => house.receivers.filter((receiver) => receiver.online);

/** Names the receiver if there are others. */
export const inputRow = (input: Omit<FoundInput, 'linkable'>): Row => ({
  ...thing('input', `${input.receiverId}.${input.id}`, input.name),
  detail: reachable().length > 1 ? input.receiverName : '',
  icon: inputIcon(input),
});

/** The inputs and presets of all receivers. One that doesn't answer has none for now. */
export async function loadInputs(): Promise<{ rows: Row[]; presets: Row[]; dials: Dial[] }> {
  const receivers = reachable();
  const many = receivers.length > 1;
  const found = await Promise.all(
    receivers.map(async ({ id, name, zones }) => {
      const inputs = new Map(
        zones
          .filter((zone) => zone.music)
          .flatMap((zone) => zone.inputs)
          .filter((input) => input.id !== own)
          .map((input) => [input.id, input]),
      );
      const params = { path: { id } };
      const [tuner, stored] = await Promise.all([
        inputs.has('tuner')
          ? call(api.GET('/api/v1/receivers/{id}/tuner', { params })).catch(() => null)
          : null,
        [...inputs.values()].some((input) => input.network)
          ? call(api.GET('/api/v1/receivers/{id}/presets', { params })).catch(() => null)
          : null,
      ]);
      const where = many ? name : '';
      const presets: Row[] = [
        ...(tuner?.presets ?? []).map((preset) => ({
          ...thing('tuner', preset.id, preset.name),
          detail: facts('Tuner', where),
          icon: glyphs.radio,
        })),
        ...(stored?.items ?? []).map((preset) => ({
          ...thing('preset', preset.id, preset.name),
          pick: { item: { kind: 'preset' as const, id: preset.id }, title: preset.name, input: preset.input },
          detail: facts(preset.inputName, where),
          icon: inputIcon({ id: preset.input, network: true }),
        })),
      ];
      const sources = [...inputs.values()]
        .sort((a, b) => Number(a.network) - Number(b.network))
        .map((input) => inputRow({ ...input, receiverId: id, receiverName: name }));
      return { rows: [...presets, ...sources], presets, dials: tuner ? [{ receiverId: id, bands: tuner.bands }] : [] };
    }),
  );
  return {
    rows: found.flatMap(({ rows }) => rows),
    presets: found.flatMap(({ presets }) => presets),
    dials: found.flatMap(({ dials }) => dials),
  };
}

/** Case, accents, vowel points, and quotes don't matter. Hebrew abbreviations have quotes of two kinds. */
const plain = (text: string) => text.normalize('NFKD').replace(/[\p{M}"'’”׳״]/gu, '').toLowerCase();

/** The presets with these words in their names. The server's search doesn't know them, because receivers keep them. */
export function presetRows(text: string, presets: Row[]): Row[] {
  const wanted = plain(text);
  return wanted ? presets.filter((row) => plain(row.title).includes(wanted)) : [];
}

/** What a tuner plays at the frequency that people typed, such as "93.9". */
export function dialRows(text: string, dials: Dial[]): Row[] {
  if (!/^\D{0,3}\d+([.,]\d+)?\s*([km]hz)?$/i.test(text.trim())) return [];
  return dials.flatMap(({ receiverId, bands }) => {
    const at = parseFrequency(text, bands);
    if (!at) return [];
    return {
      ...thing('tuner', `${receiverId}:${at.band}:${at.frequency}`, tunedTo(at)),
      detail: facts('Tuner', house.receivers.length > 1 && house.receiver(receiverId)?.name),
      icon: glyphs.radio,
    };
  });
}

/** Where people start to look. */
export function places(all: boolean, inputs: () => Promise<Row[]>): Row[] {
  const place = (title: string, icon: string, lists: () => Paged<Row>[], empty: string, first?: Row): Row => ({
    key: title,
    title,
    icon,
    open: () => ({ title, whole: first, lists: lists(), empty }),
  });
  const songs = { ...thing('playlist', 'songs', 'All songs'), icon: glyphs.song };
  const roots = () =>
    paged(
      (query) => call(api.GET('/api/v1/library/folders', { params: { query } })),
      folderRow,
    );
  const rows = [
    place('Playlists', glyphs.queue, () => [whole(loadPlaylists)], 'No playlists yet'),
    place(
      'Stations',
      glyphs.radio,
      () => [whole(async () => (await call(api.GET('/api/v1/stations'))).items.map(stationRow))],
      'No stations yet',
    ),
    place(
      'Albums',
      glyphs.album,
      () => [paged((query) => call(api.GET('/api/v1/library/albums', { params: { query } })), albumRow)],
      'No albums yet',
    ),
    place(
      'Artists',
      glyphs.artist,
      () => [paged((query) => call(api.GET('/api/v1/library/artists', { params: { query } })), artistRow)],
      'No artists yet',
    ),
    place(
      'Songs',
      glyphs.song,
      () => [paged((query) => call(api.GET('/api/v1/library/tracks', { params: { query } })), songRow)],
      'No songs yet',
      songs,
    ),
    place(
      'Genres',
      glyphs.genre,
      () => [paged((query) => call(api.GET('/api/v1/library/genres', { params: { query } })), genreRow)],
      'No genres yet',
    ),
    place('Folders', glyphs.folder, () => [roots()], 'No music folders yet'),
    place('Inputs and presets', glyphs.inputs, () => [whole(inputs)], 'No inputs here'),
  ];
  if (!all) return rows;
  return [
    ...rows,
    place('Scenes', glyphs.scene, () => [whole(loadScenes)], 'No scenes yet'),
    place('Announcements', glyphs.announcement, () => [whole(loadAnnouncements)], 'No announcements yet'),
  ];
}

