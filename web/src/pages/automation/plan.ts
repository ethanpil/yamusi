// The form of a schedule: what it starts with, what is wrong with it, and what the server gets.
import type { PlayItem, Schedule, SchedulePlan, Weekday } from '$lib/api/types';
import type { Content, ScheduleForm } from '$lib/automation.svelte';
import { cut } from '$lib/bidi';
import { house } from '$lib/house.svelte';
import { week } from '$lib/times';
import { hasOrder, hasSongs, misfit } from './kinds';

/** As long as the server allows. */
export const maxName = 60;
export const defaultLength = 60;
const defaultStart = '07:00';
const defaultVolume = 30;

export type Ends = 'music' | 'time' | 'length';
export type Repeat = NonNullable<SchedulePlan['repeat']>;

/** Everything in the form, also what doesn't count at the moment, so that nothing is lost when people change their mind. */
export interface Draft {
  name: string;
  content: Content | null;
  zoneIds: string[];
  once: boolean;
  /** Empty for the next day on which the start is still to come. */
  date: string;
  weekdays: Weekday[];
  start: string;
  ends: Ends;
  end: string;
  length: number;
  setsVolume: boolean;
  volume: number;
  fadeIn: number;
  shuffle: boolean;
  repeat: Repeat;
}

/** Where a problem shows. */
export type Field = 'name' | 'content' | 'zones' | 'day' | 'time' | 'other';
export interface Problem {
  field: Field;
  text: string;
}

export function draftOf({ from, id, content }: ScheduleForm): Draft {
  if (!from) {
    return {
      name: cut(content?.title ?? '', maxName),
      content: content ?? null,
      zoneIds: [],
      once: false,
      date: '',
      weekdays: [],
      start: defaultStart,
      ends: 'music',
      end: '',
      length: defaultLength,
      setsVolume: true,
      volume: defaultVolume,
      fadeIn: 0,
      shuffle: false,
      repeat: 'off',
    };
  }
  return {
    name: id ? from.name : `${cut(from.name, maxName - 5)} copy`,
    content: contentOf(from),
    zoneIds: from.zoneIds ?? [],
    once: !!from.date,
    // The day of a copy could have passed.
    date: id ? (from.date ?? '') : '',
    weekdays: from.weekdays ?? [],
    start: from.start,
    ends: from.end ? 'time' : from.length ? 'length' : 'music',
    end: from.end ?? '',
    length: from.length ?? defaultLength,
    setsVolume: from.volume !== undefined,
    volume: from.volume ?? defaultVolume,
    fadeIn: from.fadeIn ?? 0,
    shuffle: from.item?.shuffle ?? false,
    repeat: from.repeat ?? 'off',
  };
}

export const contentOf = ({ item, sceneId, itemName, missing }: Schedule): Content => ({
  item,
  sceneId,
  title: itemName,
  missing,
});

/** What the content allows. item is what plays: that of the content, or that of its scene. */
export function limitsOf({ content, repeat: wanted, ends }: Draft, item: PlayItem | undefined) {
  const scene = !!content?.sceneId;
  const songs = !scene && hasSongs(item);
  const order = !scene && hasOrder(item);
  /** All of one song is that song. */
  const repeat: Repeat = wanted === 'all' && !order ? 'one' : wanted;
  /** It's over at once, so it has no end. */
  const brief = !!content && (item?.kind === 'announcement' || !item);
  const endless = !!item && !brief && (!hasSongs(item) || (songs && repeat !== 'off'));
  return {
    brief,
    /** It never ends by itself. */
    endless,
    /** How it ends. What has no end of its own needs another. */
    ends: endless && ends === 'music' ? ('length' as const) : ends,
    /** A scene has its own zones and volumes, and an announcement its own volume. */
    zones: !scene,
    volume: !scene && item?.kind !== 'announcement',
    songs,
    order,
    repeat,
  };
}

/** The first problem from the top of the form, or null. */
export function check(draft: Draft, item: PlayItem | undefined): Problem | null {
  const { content, zoneIds, once, weekdays, start, end } = draft;
  const { brief, ends, zones } = limitsOf(draft, item);
  if (!content) return { field: 'content', text: 'Choose what to play.' };
  if (content.missing) return { field: 'content', text: 'This was deleted. Choose something else.' };
  if (zones && !zoneIds.length) return { field: 'zones', text: 'Choose at least one zone.' };
  const wrong = zones && misfit(content, house.sort(zoneIds)); // Without those that are gone at the moment.
  if (wrong) return { field: 'zones', text: wrong };
  if (!once && !weekdays.length) return { field: 'day', text: 'Choose at least one day.' };
  if (!start) return { field: 'time', text: 'Choose a start time.' };
  if (!brief && ends === 'time' && !end) return { field: 'time', text: 'Choose an end time.' };
  if (!draft.name.trim()) return { field: 'name', text: 'Enter a name.' };
  return null;
}

export function planOf(
  draft: Draft,
  item: PlayItem | undefined,
  { enabled, date }: { enabled: boolean; date: string },
): SchedulePlan {
  const { content } = draft;
  const can = limitsOf(draft, item);
  return {
    name: draft.name.trim(),
    enabled,
    start: draft.start,
    ...(draft.once ? { date } : { weekdays: week().filter((day) => draft.weekdays.includes(day)) }),
    ...(!can.brief && can.ends === 'time' && { end: draft.end }),
    ...(!can.brief && can.ends === 'length' && { length: draft.length }),
    ...(content?.sceneId
      ? { sceneId: content.sceneId }
      : {
          item: content?.item && {
            ...content.item,
            shuffle: (can.order && draft.shuffle) || undefined,
          },
          zoneIds: draft.zoneIds,
        }),
    ...(can.volume && {
      volume: draft.setsVolume ? draft.volume : undefined,
      fadeIn: draft.fadeIn || undefined,
    }),
    ...(can.songs && can.repeat !== 'off' && { repeat: can.repeat }),
  };
}

/** What the server says has no field with it, but its sentences are few. See internal/schedule/check.go. */
const answers: [RegExp, Field][] = [
  [/ only plays on .*\. Choose other zones\.$/, 'zones'], // First, because names can look like the others.
  [/^This (overlaps|doesn't end|still plays)|^Choose an? (start|end|length)/, 'time'],
  [/^This time has passed|^Choose (a|either a) date/, 'day'],
  [/^(What this plays|This announcement)|^Choose what|was deleted\. Choose something/, 'content'],
  [/end time or a length/, 'time'],
  [/zone/, 'zones'],
  [/schedule name/, 'name'],
];

export function placeOf(text: string): Field {
  return answers.find(([pattern]) => pattern.test(text))?.[1] ?? 'other';
}
