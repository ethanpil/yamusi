import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { fakeServer, fakeUploads, json } from '../../test/fakes';
import { household } from '../../test/house';
import AnnounceDialog from '../../pages/announcements/AnnounceDialog.svelte';
import { actions } from '../actions.svelte';
import { chooser } from '../chooser.svelte';
import { house } from '../house.svelte';
import { questions } from '../questions.svelte';
import { router } from '../router.svelte';
import { selection } from '../selection.svelte';
import { toasts } from '../toasts.svelte';
import { Announcer } from './announcer.svelte';
import { preview } from './preview.svelte';
import { Recorder } from './recorder.svelte';

const clip = {
  id: 'c1',
  saved: false,
  duration: 3,
  audioUrl: '/api/v1/announcements/c1/audio',
  createdAt: '2026-01-01T00:00:00Z',
};
const outcome = (more = {}) => json(200, { failed: [], late: [], skipped: [], ...more });
const texts = () => toasts.items.map((toast) => toast.text);
const playRoute = 'POST /api/v1/announcements/c1/play';

/** A recorder whose microphone always works. */
class FakeRecorder extends Recorder {
  override start = async () => true;
  override stop = async () => new Blob(['sound']);
  override cancel = () => {};
}

let now = 0;
beforeEach(() => {
  now = 1000;
  vi.spyOn(performance, 'now').mockImplementation(() => now);
  house.update(household());
  selection.clear();
  toasts.items = [];
});
afterEach(() => vi.restoreAllMocks());

describe('Announcer', () => {
  const play = vi.fn((_body: unknown) => outcome());
  const remove = vi.fn(() => new Response(null, { status: 204 }));

  function setUp() {
    play.mockClear();
    remove.mockClear();
    fakeServer({ [playRoute]: play, 'DELETE /api/v1/announcements/c1': remove });
    const uploads = fakeUploads({ 'POST /api/v1/announcements': () => json(201, clip) });
    return { announcer: new Announcer(new FakeRecorder()), uploads };
  }

  it('sends when someone lets go, only to the selected zones', async () => {
    const { announcer } = setUp();
    selection.pick(['a.zone2']);
    await announcer.record({ quick: true, held: true });
    expect(announcer.step).toBe('recording');
    selection.pick(['b.main']); // The dialog named Kitchen.
    now += 2000;
    announcer.release();
    await vi.waitFor(() => expect(play).toHaveBeenCalledWith({ zoneIds: ['a.zone2'] }));
    await vi.waitFor(() => expect(texts()).toEqual(['Announcement is playing in Kitchen']));
    expect(announcer.step).toBe('closed');
    expect(remove).not.toHaveBeenCalled();
    toasts.items[0]?.action?.run();
    expect(announcer.naming?.id).toBe('c1');
  });

  it('goes on after a tap, and after a press that something else ended', async () => {
    const { announcer, uploads } = setUp();
    await announcer.record({ quick: true, held: true });
    now += 100;
    announcer.release();
    expect(announcer.step).toBe('recording');
    announcer.close();
    await announcer.record({ quick: true, held: true });
    now += 2000;
    announcer.loosen();
    announcer.release();
    expect(announcer.step).toBe('recording');
    expect(uploads).not.toHaveBeenCalled();
  });

  it('keeps the recording if nobody chooses a zone', async () => {
    const { announcer } = setUp();
    await announcer.record({ quick: true });
    void announcer.finish(true);
    await vi.waitFor(() => expect(chooser.title).toBe('your announcement'));
    chooser.answer(null);
    await vi.waitFor(() => expect(announcer.step).toBe('review'));
    expect(play).not.toHaveBeenCalled();
    const left = announcer.leave();
    expect(questions.current?.title).toBe('Discard this recording?');
    questions.answer(null);
    await left;
    expect(announcer.step).toBe('review');
    announcer.close();
    await vi.waitFor(() => expect(remove).toHaveBeenCalledOnce());
  });

  it('sends it again after the connection was gone, but not what the server refused', async () => {
    const { announcer } = setUp();
    fakeUploads({});
    await announcer.record({ quick: false });
    await announcer.finish(false);
    expect([announcer.step, announcer.again]).toEqual(['failed', true]);
    fakeUploads({ 'POST /api/v1/announcements': () => json(422, { detail: 'This recording is silent.' }) });
    await announcer.retry();
    expect([announcer.step, announcer.again, announcer.problem]).toEqual([
      'failed',
      false,
      'This recording is silent.',
    ]);
  });

  it('listens first again after a failure, if someone wanted that', async () => {
    const { announcer } = setUp();
    selection.pick(['a.zone2']);
    fakeUploads({ 'POST /api/v1/announcements': () => json(400, { detail: 'The upload stopped halfway. Try again.' }) });
    await announcer.record({ quick: true });
    await announcer.finish(false);
    expect([announcer.step, announcer.again]).toEqual(['failed', true]);
    fakeUploads({ 'POST /api/v1/announcements': () => json(201, clip) });
    await announcer.retry();
    expect(announcer.step).toBe('review');
    expect(play).not.toHaveBeenCalled();
  });

  it('keeps the volume and shows the problem when it could not play', async () => {
    const { announcer } = setUp();
    selection.pick(['a.zone2']);
    toasts.show('Old news');
    await announcer.record({ quick: false });
    await announcer.finish(false);
    const dialog = render(AnnounceDialog, { announcer });
    expect(screen.queryByText('Old news')).toBeNull();
    await userEvent.click(screen.getByRole('switch', { name: 'Set volume' }));
    announcer.volume = 12;
    dialog.unmount(); // As in App while it plays.
    play.mockImplementationOnce(() => json(503, { detail: "Kitchen doesn't answer." }));
    await announcer.play();
    expect(announcer.step).toBe('review');
    render(AnnounceDialog, { announcer });
    expect(screen.getByRole('slider', { name: 'Announcement volume' })).toHaveValue('12');
    expect(await screen.findByText("Kitchen doesn't answer.")).toBeVisible();
    expect(screen.queryByText('Old news')).toBeNull();
    play.mockImplementationOnce(() => json(503, { detail: 'Kitchen is off.' }));
    await announcer.play();
    expect(await screen.findByText('Kitchen is off.')).toBeVisible();
    expect(screen.queryByText("Kitchen doesn't answer.")).toBeNull(); // That was the time before.
    await announcer.play();
    expect(play).toHaveBeenLastCalledWith({ zoneIds: ['a.zone2'], volume: 12 });
    await announcer.record({ quick: false });
    expect(announcer.volume).toBeUndefined();
  });

  it('asks before it throws away what it sends, and does not play it meanwhile', async () => {
    const { announcer } = setUp();
    selection.pick(['a.zone2']);
    for (const answer of [null, 'discard']) {
      let arrive = (_: Response) => {};
      const arrived = new Promise<Response>((resolve) => (arrive = resolve));
      fakeUploads({ 'POST /api/v1/announcements': () => arrived });
      play.mockClear();
      await announcer.record({ quick: true });
      const sent = announcer.finish(true);
      expect(announcer.step).toBe('sending');
      const left = announcer.leave();
      expect(questions.current?.title).toBe('Discard this recording?');
      arrive(json(201, clip));
      await vi.waitFor(() => expect(announcer.clip).not.toBeNull());
      expect(play).not.toHaveBeenCalled();
      questions.answer(answer);
      await Promise.all([left, sent]);
      expect(play).toHaveBeenCalledTimes(answer ? 0 : 1);
      expect(announcer.step).toBe('closed');
    }
    await vi.waitFor(() => expect(remove).toHaveBeenCalledOnce());
  });

  it('keeps the recording for the form of its name when the dialog closes', async () => {
    const { announcer } = setUp();
    const patch = vi.fn((_: unknown) => json(200, clip));
    fakeServer({ 'PATCH /api/v1/announcements/c1': patch, 'DELETE /api/v1/announcements/c1': remove });
    await announcer.record({ quick: false });
    await announcer.finish(false);
    render(AnnounceDialog, { announcer });
    announcer.naming = announcer.clip;
    router.visits++; // Such as with Back.
    await vi.waitFor(() => expect(announcer.step).toBe('closed'));
    await announcer.save('Dinner');
    expect(patch).toHaveBeenCalledWith({ name: 'Dinner' });
    expect(remove).not.toHaveBeenCalled();
  });

  it('suggests no half of an emoji', async () => {
    const { announcer } = setUp();
    await announcer.upload(new File(['x'], `${'a'.repeat(99)}🔔.wav`));
    expect(announcer.suggested).toBe('a'.repeat(99));
  });

  it('refuses a file that is too large before it sends it', async () => {
    const { announcer, uploads } = setUp();
    const file = new File(['x'], 'Dinner bell.wav');
    Object.defineProperty(file, 'size', { value: 51 * 1024 * 1024 });
    await announcer.upload(file);
    expect(announcer.step).toBe('failed');
    expect(uploads).not.toHaveBeenCalled();
    await announcer.upload(new File(['x'], 'Dinner bell.wav'));
    expect([announcer.step, announcer.suggested]).toEqual(['review', 'Dinner bell']);
  });
});

it('ends the download of what someone stops', () => {
  const load = vi.fn();
  class FakeAudio {
    src = 'x';
    load = () => load(this.src);
    play = () => Promise.resolve();
    pause() {}
    removeAttribute = () => (this.src = '');
  }
  vi.stubGlobal('Audio', FakeAudio);
  preview.play(clip);
  preview.stop();
  expect(load).toHaveBeenCalledExactlyOnceWith('');
});

describe('Recorder', () => {
  afterEach(() => vi.unstubAllGlobals());

  it.each([
    ['NotAllowedError', /blocked/],
    ['NotFoundError', /No microphone/],
    ['NotReadableError', /doesn't answer/],
  ])('explains %s', async (name, text) => {
    const getUserMedia = () => Promise.reject(new DOMException('', name));
    vi.stubGlobal('navigator', { mediaDevices: { getUserMedia } });
    await expect(new Recorder().start()).rejects.toThrow(text);
  });

  it('asks for HTTPS where browsers hide the microphone', async () => {
    vi.stubGlobal('navigator', {});
    vi.stubGlobal('isSecureContext', false);
    await expect(new Recorder().start()).rejects.toThrow(/HTTPS/);
  });

  it('lets go of a microphone that comes too late', async () => {
    const stop = vi.fn();
    let give = (_stream: object) => {};
    const getUserMedia = () => new Promise((resolve) => (give = resolve));
    vi.stubGlobal('navigator', { mediaDevices: { getUserMedia } });
    const recorder = new Recorder();
    const started = recorder.start();
    recorder.cancel();
    give({ getTracks: () => [{ stop }] });
    expect(await started).toBe(false);
    expect(stop).toHaveBeenCalledOnce();
  });
});

describe('announce', () => {
  const bell = { id: 'c1', name: 'Dinner bell' };

  it('tells which zones it left out', async () => {
    fakeServer({ [playRoute]: () => outcome({ skipped: ['b.main'] }) });
    selection.set(['a.zone2', 'b.main']);
    expect(await actions.announce(bell, { volume: 40 })).toBe(true);
    expect(texts()).toEqual(['Dinner bell is playing in Kitchen', 'Den skipped: do not disturb']);
  });

  it('says that it waits for another one', async () => {
    fakeServer({ [playRoute]: () => outcome({ queued: true }) });
    selection.set(['a.zone2']);
    await actions.announce(bell);
    expect(texts()).toEqual(['Dinner bell waits for another one']);
  });

  it('plays once after a double tap', async () => {
    const play = vi.fn(() => outcome());
    fakeServer({ [playRoute]: play });
    selection.set(['a.zone2']);
    expect(await Promise.all([actions.announce(bell), actions.announce(bell)])).toEqual([true, false]);
    expect(play).toHaveBeenCalledOnce();
  });
});
