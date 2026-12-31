import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeEventSource, fakeServer, json } from '../test/fakes';
import { household, stream } from '../test/house';
import { actions } from './actions.svelte';
import type { Track } from './api/types';
import { chooser } from './chooser.svelte';
import { house } from './house.svelte';
import { live } from './live.svelte';
import { questions } from './questions.svelte';
import { selection } from './selection.svelte';
import { toasts } from './toasts.svelte';
import ChooserDialog from './zones/ChooserDialog.svelte';

const album = { kind: 'album', id: '5', title: 'Paper Moons' } as const;
const done = (more = {}) => json(200, { failed: [], late: [], ...more });
const conflict = json.bind(null, 409, {
  kind: 'shared',
  title: 'Change more zones?',
  body: 'This also affects Living room.',
  options: [
    { id: 'add:a.main', label: 'Play there too', zoneIds: ['a.main', 'a.zone2'] },
    { id: 'stop:a.main', label: 'Stop that zone', zoneIds: ['a.zone2'] },
  ],
});
const texts = () => toasts.items.map((toast) => toast.text);

beforeEach(() => {
  house.update(household());
  selection.clear();
  toasts.items = [];
});

describe('move', () => {
  const playing = () => {
    const now = { kind: 'track' as const, title: 'Rain' };
    house.update(household({ streams: [stream('s1', ['a.main', 'a.zone2'], { now })] }));
    selection.set(['a.main', 'b.main']);
    return house.streams[0]!;
  };

  it('asks where to, selects those zones, and Undo selects the old ones', async () => {
    const move = vi.fn((_body: unknown) => done({ undoId: 'u1' }));
    fakeServer({ 'POST /api/v1/streams/s1/move': move, 'POST /api/v1/undo/u1': () => done() });
    const moved = actions.move(playing());
    expect([chooser.title, chooser.purpose]).toEqual(['Rain', 'move']);
    chooser.answer(['b.main']);
    expect(await moved).toBe(true);
    // Only the selected zones that hear it stop without a question.
    expect(move.mock.calls[0]?.[0]).toEqual({ zoneIds: ['a.main'], toZoneIds: ['b.main'] });
    expect(texts()).toEqual([`Rain moved to ${house.title(['b.main'])}`]);
    expect(selection.ids).toEqual(['b.main']);
    expect(actions.starting).toBeNull();
    toasts.items[0]?.action?.run();
    await vi.waitFor(() => expect(selection.ids).toEqual(['a.main', 'b.main']));
  });

  it('keeps the selection if the music stays', async () => {
    const answers = [conflict, () => json(422, { detail: 'It is offline' })];
    fakeServer({ 'POST /api/v1/streams/s1/move': () => answers.shift()!() });
    for (const cancel of [true, false]) {
      const moved = actions.move(playing());
      chooser.answer(['b.main']);
      if (cancel) {
        await vi.waitFor(() => expect(questions.current).not.toBeNull());
        questions.answer(null);
      }
      expect(await moved).toBe(false);
      expect(selection.ids).toEqual(['a.main', 'b.main']);
    }
  });

  it('sends nothing for no zones, or the same ones', async () => {
    const fetch = fakeServer({});
    for (const zones of [null, ['a.zone2', 'a.main']]) {
      const moved = actions.move(playing());
      chooser.answer(zones);
      expect(await moved).toBe(false);
    }
    expect(fetch).not.toHaveBeenCalled();
  });
});

describe('play', () => {
  it('plays in the selected zones, and undoes it', async () => {
    const undo = vi.fn(() => done());
    const play = vi.fn((_body: unknown) => done({ undoId: 'u1' }));
    fakeServer({ 'POST /api/v1/play': play, 'POST /api/v1/undo/u1': undo });
    selection.pick(['a.main', 'a.zone2']);
    expect(await actions.play(album)).toBe(true);
    expect(play.mock.calls[0]?.[0]).toEqual({
      zoneIds: ['a.main', 'a.zone2'],
      item: { kind: 'album', id: '5' },
      mode: 'replace',
    });
    expect(texts()).toEqual(['Paper Moons is playing in Cooking']);
    toasts.items[0]?.action?.run();
    await vi.waitFor(() => expect(undo).toHaveBeenCalled());
  });

  it('asks where to play if nothing is selected, and Undo clears the selection again', async () => {
    fakeServer({
      'POST /api/v1/play': () => done({ undoId: 'u1' }),
      'POST /api/v1/undo/u1': () => done(),
    });
    const played = actions.play(album);
    expect(chooser.title).toBe('Paper Moons');
    chooser.answer(['b.main']);
    expect(await played).toBe(true);
    expect(selection.ids).toEqual(['b.main']);
    toasts.items[0]?.action?.run();
    await vi.waitFor(() => expect(selection.ids).toEqual([]));
  });

  it('does nothing if the person cancels', async () => {
    const fetch = fakeServer({});
    const played = actions.play(album);
    chooser.answer(null);
    expect(await played).toBe(false);
    expect(fetch).not.toHaveBeenCalled();
    expect(texts()).toEqual([]);
  });

  it('asks where when only a zone without music is selected', () => {
    selection.pick(['a.zone4']);
    void actions.play(album);
    expect(chooser.title).toBe('Paper Moons');
    chooser.answer(null);
  });

  it('asks about other zones, and selects what was chosen', async () => {
    const play = vi.fn((body: unknown) => ((body as { resolve?: string }).resolve ? done() : conflict()));
    fakeServer({ 'POST /api/v1/play': play });
    selection.pick(['a.zone2']);
    const played = actions.play(album);
    await vi.waitFor(() => expect(questions.current?.title).toBe('Change more zones?'));
    expect(actions.starting?.title).toBe('Paper Moons');
    questions.answer('add:a.main');
    expect(await played).toBe(true);
    expect(play.mock.lastCall?.[0]).toMatchObject({ zoneIds: ['a.zone2'], resolve: 'add:a.main' });
    expect(selection.title).toBe('Cooking');
    expect(texts()).toEqual(['Paper Moons is playing in Cooking']);
    expect(actions.starting).toBeNull();
  });

  it('leaves the selection alone if the person went on to another zone', async () => {
    let answer: ((response: Response) => void) | undefined;
    fakeServer({ 'POST /api/v1/play': () => new Promise((r) => (answer = r)) as never });
    selection.pick(['a.zone2']);
    const played = actions.play(album);
    selection.pick(['b.main']);
    await vi.waitFor(() => expect(answer).toBeDefined());
    answer?.(done());
    await played;
    expect(selection.ids).toEqual(['b.main']);
  });

  it('tunes through the receiver, which keeps the zones together', async () => {
    const tune = vi.fn((_body: unknown) => done());
    fakeServer({ 'POST /api/v1/receivers/a/tuner/tune': tune });
    selection.pick(['a.main']);
    await actions.play({ kind: 'tuner', id: 'a:fm:93900', title: 'FM 93.90 MHz' });
    expect(tune.mock.calls[0]?.[0]).toEqual({ zoneIds: ['a.main'], band: 'fm', frequency: 93900 });
    expect(texts()).toEqual(['FM 93.90 MHz is playing in Living room']);
  });

  it('says which zones failed or are late, and names the others', async () => {
    fakeServer({
      'POST /api/v1/play': () =>
        done({ failed: [{ zoneId: 'b.main', text: "Den doesn't answer." }], late: ['a.main'] }),
    });
    selection.set(['a.main', 'b.main']);
    await actions.play(album);
    expect(texts()).toEqual([
      "Den doesn't answer.",
      'Still connecting: Living room',
      'Paper Moons is playing in Living room',
    ]);
  });

  it('says nothing if a newer request took over', async () => {
    fakeServer({ 'POST /api/v1/play': () => done({ superseded: true }) });
    selection.pick(['a.main']);
    expect(await actions.play(album)).toBe(false);
    expect(texts()).toEqual([]);
  });

  it('shows why it failed', async () => {
    fakeServer({ 'POST /api/v1/play': () => json(422, { detail: 'There are no songs here.' }) });
    selection.pick(['a.main']);
    expect(await actions.play(album)).toBe(false);
    expect(texts()).toEqual(['There are no songs here.']);
  });

  it('tells adding to a queue from starting an empty one', async () => {
    let added = true;
    fakeServer({ 'POST /api/v1/play': () => done({ undoId: added ? undefined : 'u', added }) });
    selection.pick(['a.main']);
    await actions.play(album, 'next');
    added = false;
    await actions.play(album, 'end');
    expect(texts()).toEqual(['Paper Moons plays next', 'Paper Moons is playing in Living room']);
  });
});

it('shows that music starts when it is added where nothing plays', async () => {
  const seen: boolean[] = [];
  fakeServer({
    'POST /api/v1/play': () => {
      seen.push(!!actions.starting);
      return done({});
    },
  });
  selection.pick(['b.main']);
  await actions.play(album, 'end');
  selection.pick(['a.main']);
  await actions.play(album, 'end');
  expect(seen).toEqual([true, false]);
  expect(actions.starting).toBeNull();
});

describe('favorites', () => {
  it('keeps the heart until the songs loaded again', async () => {
    FakeEventSource.install();
    fakeServer({ 'PUT /api/v1/library/tracks/1/favorite': () => new Response(null, { status: 204 }) });
    live.start();
    const news = () => FakeEventSource.last.send('changed', { topic: 'favorites' });
    const song = (favorite: boolean) => ({ id: '1', title: 'First Light', favorite }) as Track;
    const old = song(false);
    expect(actions.isFavorite(old)).toBe(false);
    const saved = actions.favorite(old, true);
    expect(actions.isFavorite(old)).toBe(true);
    news(); // It can be here before the answer, and before the list.
    await saved;
    expect(actions.isFavorite(old)).toBe(true);
    expect(actions.isFavorite(song(true))).toBe(true);
    news(); // Somebody else takes it away.
    expect(actions.isFavorite(old)).toBe(true);
    expect(actions.isFavorite(song(false))).toBe(false);
    live.stop();
  });

  it('takes the heart back if it was not saved', async () => {
    fakeServer({});
    const song = { id: '2', title: 'Tides', favorite: false } as Track;
    await actions.favorite(song, true);
    expect(actions.isFavorite(song)).toBe(false);
  });
});

describe('queue changes', () => {
  it('asks once, then sends the answer along', async () => {
    const patch = vi.fn((body: unknown) =>
      (body as { resolve?: string }).resolve ? new Response(null, { status: 204 }) : conflict(),
    );
    fakeServer({ 'PATCH /api/v1/streams/s9/queue': patch });
    selection.pick(['a.main']);
    const music = stream('s9', ['a.main', 'a.zone2']);
    const first = actions.order(music, { shuffle: true });
    await vi.waitFor(() => expect(questions.current).not.toBeNull());
    questions.answer('add:a.main');
    expect(await first).toBe(true);
    expect(await actions.order(music, { repeat: 'all' })).toBe(true);
    expect(patch).toHaveBeenCalledTimes(3);
    expect(patch.mock.lastCall?.[0]).toEqual({
      zoneIds: ['a.main'],
      repeat: 'all',
      resolve: 'add:a.main',
    });
  });

  it('offers to undo the latest one, unless a later change is in the way', async () => {
    let undoId = 'u1';
    const undo = vi.fn(() => done());
    fakeServer({
      'POST /api/v1/play': () => done({ undoId, added: true, streamId: 's9' }),
      'POST /api/v1/streams/s9/queue/remove': () => done({ undoId }),
      'POST /api/v1/streams/s9/queue/clear': () => done({ undoId }),
      'POST /api/v1/streams/s9/queue/move': () => done({ undoId: 'u4' }),
      'PATCH /api/v1/streams/s9/queue': () => new Response(null, { status: 204 }),
      'POST /api/v1/undo/u3': undo,
    });
    selection.pick(['a.main']);
    const music = stream('s9', ['a.main']);
    await actions.play(album, 'end');
    expect(texts()).toEqual(['Added to queue']);
    undoId = 'u2';
    await actions.removeFromQueue(music, ['1']);
    expect(texts()).toEqual(['Removed from queue']);
    undoId = 'u3';
    await actions.clearQueue(music);
    expect(texts()).toEqual(['Queue cleared']);
    await actions.order(music, { repeat: 'all' });
    toasts.items[0]?.action?.run();
    await vi.waitFor(() => expect(undo).toHaveBeenCalled());
    await actions.moveInQueue(music, '1');
    expect(texts()).toEqual([]);
  });
});

describe('volume', () => {
  it('sends the newest value, and skips those in between', async () => {
    const seen: number[] = [];
    fakeServer({
      'PUT /api/v1/zones/volume': (body) => {
        seen.push((body as { volume: number }).volume);
        return new Response(null, { status: 204 });
      },
    });
    for (let volume = 1; volume <= 20; volume++) actions.volume(['a.main'], volume);
    await vi.waitFor(() => expect(seen).toEqual([1, 20]));
  });
});

describe('input', () => {
  const hdmi = { id: 'hdmi1', name: 'TV', network: false, linkable: true };

  it('offers only zones of its receiver, and names it', async () => {
    const put = vi.fn((_body: unknown) => done());
    fakeServer({ 'PUT /api/v1/zones/input': put });
    const played = actions.input(hdmi, 'a');
    render(ChooserDialog, { chooser });
    const names = [...document.querySelectorAll('strong')].map((name) => name.textContent);
    expect(names).toEqual(['Cooking', 'RX-A6A, all zones', 'Living room', 'Kitchen', 'Patio']);
    await userEvent.click(screen.getByRole('button', { name: /^Kitchen/ }));
    await userEvent.click(screen.getByRole('button', { name: 'Play in Kitchen' }));
    expect(await played).toBe(true);
    expect(put.mock.calls[0]?.[0]).toEqual({ zoneIds: ['a.zone2'], input: 'hdmi1', receiverId: 'a' });
  });

  it('never plays the input of another receiver instead', async () => {
    const put = vi.fn((_body: unknown) => done());
    fakeServer({ 'PUT /api/v1/zones/input': put });
    selection.set(['b.main']);
    await actions.input(hdmi, 'a');
    expect(put.mock.calls[0]?.[0]).toMatchObject({ receiverId: 'a' });
  });
});
