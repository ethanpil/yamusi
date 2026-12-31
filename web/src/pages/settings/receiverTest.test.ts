import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ReceiverTest as Test, State } from '$lib/api/types';
import { house } from '$lib/house.svelte';
import { live } from '$lib/live.svelte';
import { watchNotices } from '$lib/notices';
import { testPage } from '$lib/receiverTest';
import { router } from '$lib/router.svelte';
import { toasts } from '$lib/toasts.svelte';
import TestBanner from '$lib/ui/TestBanner.svelte';
import { FakeEventSource, fakeServer, json } from '../../test/fakes';
import { household } from '../../test/house';
import { findPage } from '../index';
import ReceiverTest from './ReceiverTest.svelte';
import { byReceiver, endDetail, endText, stepText } from './testing';

const salon = '\u05e1\u05dc\u05d5\u05df';
const idle: Test = { id: '', state: 'idle', receivers: [], results: [] };
const running: Test = {
  ...idle, id: 't1', state: 'running', startedAt: '2030-01-10T12:00:00Z', current: { receiver: 'Den', test: 'Pause' },
};
const result = (receiver: string, test: string, outcome: 'passed' | 'failed' | 'skipped', detail?: string) => ({
  receiver, test, outcome, detail,
});
const done: Test = {
  ...running,
  current: undefined,
  state: 'done',
  outcome: 'problems',
  endedAt: '2030-01-10T12:05:00Z',
  results: [
    result('Den', 'Play', 'passed', 'started after 1.2 s'),
    result('Patio', 'Play', 'failed', 'it did nothing'),
    result('Den', 'Hear it', 'skipped', 'nobody listened'),
  ],
  report: '--- yamusi check ---\n',
};
const music = {
  id: 'r1', at: '2030-01-10T12:00:01Z', reason: 'A receiver test stopped this', zoneIds: ['b.main'],
  now: { kind: 'track' as const, title: 'Harbour Lights' },
};
const question = (id: string) => ({ id, text: `Do you hear quiet beeps in Den? (${id})`, endsAt: '2030-01-10T12:03:00Z' });
const press = (name: string) => userEvent.click(screen.getByRole('button', { name }));
const nothing = () => new Response(null, { status: 204 });

let now: Test;
const post = vi.fn((_body: unknown) => json(200, (now = running)));
const answer = vi.fn((_body: unknown) => ((now = { ...now, question: undefined }), nothing()));
const stop = vi.fn(() => ((now = { ...now, state: 'restoring', question: undefined }), nothing()));

/** What the server does when the test goes on. */
function change(next: Test) {
  now = next;
  FakeEventSource.last.send('changed', { topic: 'receiver-test' });
}

beforeEach(() => {
  vi.clearAllMocks();
  toasts.clear();
  now = idle;
  house.update(household());
  FakeEventSource.install();
  live.start();
  fakeServer({
    'GET /api/v1/receiver-test': () => json(200, now),
    'POST /api/v1/receiver-test': post,
    'DELETE /api/v1/receiver-test': stop,
    'POST /api/v1/receiver-test/answer': answer,
  });
});

afterEach(() => {
  live.stop();
  vi.restoreAllMocks();
});

it('has its own page, although receivers have pages at the same place', () => {
  expect(findPage(testPage)?.page.component).toBe(ReceiverTest);
  expect(findPage('/settings/receivers/a')?.params).toEqual({ id: 'a' });
});

it('says what it does and how it ended', () => {
  expect(stepText({ ...running, state: 'preparing' })).toBe('Stopping the music…');
  expect(stepText(running)).toBe('Den: Pause…');
  expect(stepText({ ...running, current: { receiver: salon, test: 'Pause' } })).toBe(`\u2068${salon}\u2069: Pause…`);
  const both = `\u2068${salon}\u2069 with Den`;
  expect(stepText({ ...running, current: { receiver: both, test: 'Link them' } })).toBe(`${both}: Link them…`);
  expect(endText(done)).toBe('1 test failed');
  expect(endDetail(done)).toMatch(/ · 1 passed · 1 skipped$/);
  // A test that was stopped or that broke doesn't hide its failures.
  expect(endText({ ...done, outcome: 'stopped' })).toBe('Test stopped');
  expect(endDetail({ ...done, outcome: 'stopped' })).toMatch(/ · 1 passed · 1 failed · 1 skipped$/);
  expect(endDetail({ ...done, outcome: 'failed' })).toMatch(/ · 1 passed · 1 failed · 1 skipped$/);
  const untested = [result('Den', 'Find it', 'skipped', "the receiver doesn't answer")];
  expect(endText({ ...done, results: untested })).toBe('Not all receivers were tested');
  expect(endText({ ...done, outcome: 'passed' })).toBe('No tests failed');
  expect(endText({ ...done, outcome: 'passed', results: done.results.slice(0, 1) })).toBe('All tests passed');
  expect(byReceiver(done.results).map(({ receiver, results }) => [receiver, results.length])).toEqual([
    ['Den', 2],
    ['Patio', 1],
  ]);
});

describe('the page', () => {
  it('starts a test, asks, and stops it', async () => {
    render(ReceiverTest);
    await userEvent.click(await screen.findByRole('button', { name: 'Start test' }));
    expect(post).toHaveBeenCalledExactlyOnceWith({ unattended: false });
    expect(await screen.findByText('Den: Pause…')).toBeVisible();
    // Keyboards and screen readers go on where the button was.
    await vi.waitFor(() => expect(screen.getByRole('group', { name: 'Receiver test' })).toHaveFocus());

    change({ ...running, question: question('q1') });
    expect(await screen.findByRole('heading', { name: /\(q1\)/ })).toBeVisible();
    await press('No');
    expect(answer).toHaveBeenLastCalledWith({ questionId: 'q1', answer: 'no' });
    await vi.waitFor(() => expect(screen.queryByRole('button', { name: 'Yes' })).toBeNull());

    change({ ...running, question: question('q2') });
    await screen.findByRole('heading', { name: /\(q2\)/ });
    await press('Nobody can listen');
    expect(answer).toHaveBeenLastCalledWith({ questionId: 'q2', answer: 'nobody' });

    await press('Stop test');
    expect(await screen.findByText('Restoring the receivers…')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Stop test' })).toBeNull();
  });

  it('can run without questions', async () => {
    render(ReceiverTest);
    await userEvent.click(await screen.findByRole('switch', { name: 'Ask what I hear' }));
    await press('Start test');
    expect(post).toHaveBeenCalledExactlyOnceWith({ unattended: true });
  });

  it('needs a receiver that is online', async () => {
    house.update(household({ receivers: [] }));
    render(ReceiverTest);
    expect(await screen.findByText('No receivers online')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Start test' })).toBeNull();
  });

  it('says who is left out, and that do not disturb is', async () => {
    const start = async (change: (receiver: State['receivers'][number]) => void) => {
      const state = household();
      change(state.receivers.at(-1)!);
      house.update(state);
      const { unmount } = render(ReceiverTest);
      const text = (await screen.findByRole('button', { name: 'Start test' })).parentElement?.textContent;
      unmount();
      return text;
    };
    expect(await start(() => {})).not.toMatch(/offline|disturb/);
    const left = household().receivers.at(-1)!;
    expect(await start((receiver) => (receiver.online = false))).toContain(`Not tested, because offline: ${left.name}`);
    expect(await start(({ zones }) => zones.forEach((zone) => (zone.doNotDisturb = true)))).toContain(
      "Do not disturb doesn't stop the beeps.",
    );
  });

  it('keeps the focus when another browser answers or stops', async () => {
    now = { ...running, question: question('q1') };
    render(ReceiverTest);
    (await screen.findByRole('button', { name: 'Yes' })).focus();
    change(running);
    const group = () => screen.getByRole('group', { name: 'Receiver test' });
    await vi.waitFor(() => expect(group()).toHaveFocus());
    screen.getByRole('button', { name: 'Stop test' }).focus();
    change(done);
    await vi.waitFor(() => expect(group()).toHaveFocus());
    await press('Test again');
    await screen.findByRole('button', { name: 'Start test' });
    await vi.waitFor(() => expect(group()).toHaveFocus());
    // The second tap of a double tap must not hit the switch.
    expect(group()).toHaveClass('arriving');
  });

  it('shows the test of another browser when somebody was faster', async () => {
    render(ReceiverTest);
    const button = await screen.findByRole('button', { name: 'Start test' });
    post.mockImplementationOnce(() => ((now = running), json(423, { detail: 'A receiver test is running.' })));
    await userEvent.click(button);
    expect(await screen.findByRole('button', { name: 'Stop test' })).toBeVisible();
    expect(toasts.items.at(-1)?.text).toBe('A receiver test is running.');
  });

  it('shows results, the report, and only the music that this test stopped', async () => {
    const older = { ...music, id: 'r0', at: '2030-01-09T12:00:00Z', now: { kind: 'track' as const, title: 'Old' } };
    house.update(household({ resumable: [older, music] }));
    now = done;
    render(ReceiverTest);
    expect(await screen.findByRole('heading', { name: '1 test failed' })).toBeVisible();
    expect(screen.getByRole('region', { name: 'Den' })).not.toHaveTextContent('started after');
    expect(screen.getByRole('region', { name: 'Patio' })).toHaveTextContent(/Play\s*it did nothing\s*Failed/);
    expect(screen.getByRole('button', { name: 'Resume Harbour Lights' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Resume Old' })).toBeNull();
    await press('Test again');
    expect(await screen.findByRole('button', { name: 'Start test' })).toBeVisible();
  });

  it('shows a test that fails at once, such as during an announcement', async () => {
    now = done;
    render(ReceiverTest);
    await userEvent.click(await screen.findByRole('button', { name: 'Test again' }));
    const problem = 'An announcement is playing. Try again when it ends.';
    post.mockImplementationOnce(() => {
      now = { ...idle, id: 't2', state: 'done', outcome: 'failed', problem };
      return json(200, running);
    });
    await userEvent.click(await screen.findByRole('button', { name: 'Start test' }));
    expect(await screen.findByText(problem)).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Start test' })).toBeNull();
  });

  it('copies the report without the clipboard, which needs HTTPS', async () => {
    now = done;
    render(ReceiverTest);
    const button = await screen.findByRole('button', { name: 'Copy report' });
    vi.stubGlobal('navigator', { ...navigator, clipboard: undefined });
    let copied = '';
    document.execCommand = vi.fn(() => {
      const field = document.activeElement as HTMLTextAreaElement;
      copied = field.value.slice(field.selectionStart, field.selectionEnd);
      return true;
    });
    button.click();
    await vi.waitFor(() => expect(toasts.items.at(-1)?.text).toBe('Report copied'));
    expect(copied).toBe(done.report);
    vi.mocked(document.execCommand).mockReturnValue(false);
    button.click();
    await vi.waitFor(() => expect(toasts.items.at(-1)?.text).toMatch(/^Can't copy/));
    vi.unstubAllGlobals();
  });
});

describe('TestBanner', () => {
  it('is on every page but the one of the test', async () => {
    const { rerender } = render(TestBanner, { path: '/' });
    expect(screen.getByRole('status')).toBeEmptyDOMElement();
    await rerender({ test: { state: 'running', asks: false } });
    expect(screen.getByRole('link', { name: 'Show test' })).toHaveAttribute('href', testPage);
    await rerender({ test: { state: 'running', asks: true } });
    expect(screen.getByRole('status')).toHaveTextContent('The receiver test has a question. Answer');
    await rerender({ path: testPage });
    expect(screen.queryByRole('link')).toBeNull();
  });
});

it('offers stopped music after the test, because nobody can resume it earlier', () => {
  router.go('/', { replace: true });
  const send = (more: Partial<State>) => FakeEventSource.last.send('state', household(more));
  const off = watchNotices();
  send({});
  send({ resumable: [music], test: { state: 'preparing', asks: false } });
  send({ resumable: [music], test: { state: 'running', asks: false } });
  expect(toasts.items).toEqual([]);
  send({ resumable: [music] });
  expect(toasts.items.map(({ text }) => text)).toEqual([music.reason]);
  off();
});

it('offers other music on the page of the test, too', () => {
  router.go(testPage, { replace: true });
  const send = (more: Partial<State>) => FakeEventSource.last.send('state', household(more));
  const off = watchNotices();
  send({});
  send({ resumable: [music], test: { state: 'running', asks: false } });
  send({ resumable: [music] });
  expect(toasts.items).toEqual([]); // The page shows it.
  const other = { ...music, id: 'r2', reason: 'Den switched to HDMI1' };
  send({ resumable: [other, music] });
  expect(toasts.items.map(({ text }) => text)).toEqual([other.reason]);
  off();
  router.go('/', { replace: true });
});
