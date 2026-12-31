import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { ScanProgress } from '$lib/api/types';
import { house, type Entry } from '$lib/house.svelte';
import { questions } from '$lib/questions.svelte';
import EntryDialog from '$lib/zones/EntryDialog.svelte';
import { fakeServer, json } from '../../test/fakes';
import { household } from '../../test/house';
import { ago } from './ago';
import FieldDialog from './FieldDialog.svelte';
import FolderDialog from './FolderDialog.svelte';
import MusicFolders from './MusicFolders.svelte';
import { nameOf, parentOf } from './paths';
import Receiver from './Receiver.svelte';
import { scanText } from './scan';
import Settings from './Settings.svelte';
import ZoneSettings from './ZoneSettings.svelte';

const press = (name: string | RegExp) => userEvent.click(screen.getByRole('button', { name }));

beforeEach(() => house.update(household()));

it('says how long ago something was', () => {
  const now = Date.parse('2030-01-10T12:00:00Z');
  const at = (seconds: number) => ago(now - seconds * 1000, now);
  expect(at(-5)).toBe('just now');
  expect(at(59)).toBe('just now');
  expect(at(60)).toBe('1 minute ago');
  expect(at(3 * 3600 + 60)).toBe('3 hours ago');
  expect(at(86_400)).toBe('1 day ago');
  expect(at(47 * 3600)).toBe('1 day ago'); // It can be the day before yesterday.
});

it('says what the scan does', () => {
  const now = Date.parse('2030-01-10T12:00:00Z');
  const idle: ScanProgress = {
    running: false, checked: 0, total: 0, added: 0, updated: 0, removed: 0,
  };
  expect(scanText(idle, now)).toBe('Not scanned yet');
  expect(scanText({ ...idle, running: true }, now)).toBe('Counting files…');
  expect(scanText({ ...idle, running: true, checked: 1200, total: 4000 }, now)).toBe(
    'Scanning library… 1,200 of 4,000 files',
  );
  const done = { ...idle, finishedAt: '2030-01-10T11:00:00Z', added: 3, removed: 1 };
  expect(scanText(done, now)).toBe('Scanned 1 hour ago · 3 added · 1 removed');
});

it('understands paths of every system', () => {
  expect(nameOf('/srv/Music/')).toBe('Music');
  expect(nameOf('D:\\Music\\Jazz')).toBe('Jazz');
  expect(nameOf('/')).toBe('');
  expect(parentOf('/srv/Music')).toBe('/srv');
  expect(parentOf('/srv')).toBe('');
  expect(parentOf('')).toBe('');
  expect(parentOf('D:\\Music')).toBe('D:\\');
  expect(parentOf('\\\\nas\\share\\Music')).toBe('\\\\nas\\share');
});

it('says why settings are off if they did not load', async () => {
  fakeServer({});
  render(Settings);
  expect(await screen.findByText(/^Can't reach yamusi/)).toBeVisible();
  fakeServer({
    'GET /api/v1/settings': () => json(200, { scanEvery: 'weekly', onlineArt: true, radioSearch: true }),
  });
  await press('Try again');
  await expect.poll(() => screen.queryByRole('button', { name: 'Try again' })).toBeNull();
  expect(screen.getByRole('switch', { name: 'Find missing covers' })).toBeChecked();
});

it('sends only the settings that changed, so that quick changes add up', async () => {
  const patch = vi.fn((_body: unknown) => json(200, {}));
  fakeServer({
    'GET /api/v1/settings': () =>
      json(200, { scanEvery: 'weekly', onlineArt: false, radioSearch: true }),
    'PATCH /api/v1/settings': patch,
  });
  render(Settings);
  const covers = screen.getByRole('switch', { name: 'Find missing covers' });
  await vi.waitFor(() => expect(covers).toBeEnabled());
  covers.click();
  screen.getByRole('switch', { name: 'Search radio stations' }).click();
  await vi.waitFor(() => expect(patch).toHaveBeenCalledTimes(2));
  expect(patch.mock.calls.map(([body]) => body)).toEqual([{ onlineArt: true }, { radioSearch: false }]);
});

it('keeps joined names in order, and shows old folder names as text', async () => {
  const [salon, music] = ['\u05e1\u05dc\u05d5\u05df', '\u05e9\u05d9\u05e8\u05d9\u05dd'];
  house.update(household({ groups: [salon, 'Cooking'].map((name) => ({ id: name, name, icon: 'Kitchen', zoneIds: [] })) }));
  const source = {
    id: '1', name: music, path: '/srv/\ufffdf9', readablePath: `/srv/${music}`, available: true, trackCount: 1,
  };
  fakeServer({
    'GET /api/v1/tokens': () => json(200, { items: [{ id: '1', name: salon }, { id: '2', name: 'Lights' }] }),
    'GET /api/v1/library/sources': () => json(200, { items: [source] }),
  });
  render(Settings);
  expect(await screen.findByText(`\u2068${salon}\u2069, Cooking`)).toBeVisible();
  expect(await screen.findByText(`\u2068${salon}\u2069, Lights`)).toBeVisible();
  render(MusicFolders);
  expect(await screen.findByText(new RegExp(`/srv/\u2068${music}`))).toBeVisible();
});

describe('the group form', () => {
  it('needs a name and a zone', async () => {
    const post = vi.fn((_body: unknown) => json(201, {}));
    fakeServer({ 'POST /api/v1/groups': post });
    const onclose = vi.fn();
    render(EntryDialog, { onclose });
    await press('Save group');
    expect(screen.getByRole('alert')).toHaveTextContent('Enter a name.');
    await userEvent.type(screen.getByLabelText('Name'), 'Party');
    await press('Save group');
    expect(screen.getByRole('alert')).toHaveTextContent('Choose at least one zone.');
    await userEvent.click(screen.getByRole('checkbox', { name: 'Den' }));
    await press('Save group');
    await vi.waitFor(() => expect(onclose).toHaveBeenCalled());
    expect(post.mock.calls[0]?.[0]).toEqual({ name: 'Party', icon: 'Living', zoneIds: ['b.main'] });
  });

  it('tries again after a failure', async () => {
    const answers = [json(503, { detail: 'Try again.' }), json(201, {})];
    const post = vi.fn(() => answers.shift()!);
    fakeServer({ 'POST /api/v1/groups': post });
    const onclose = vi.fn();
    render(EntryDialog, { zoneIds: ['b.main'], onclose });
    await userEvent.type(screen.getByLabelText('Name'), 'Party');
    await press('Save group');
    await vi.waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('Try again.'));
    await press('Save group');
    await vi.waitFor(() => expect(onclose).toHaveBeenCalled());
  });

  it('renames a group whose zones are all gone at the moment', async () => {
    const zoneIds = ['c.main'];
    house.update(household({ groups: [{ id: 'g', name: 'Garden', icon: 'Party', zoneIds }] }));
    const put = vi.fn((_body: unknown) => json(200, {}));
    fakeServer({ 'PUT /api/v1/groups/g': put });
    const entry = { kind: 'group', id: 'g', name: 'Garden', icon: 'Party', zoneIds: [] } as Entry;
    render(EntryDialog, { entry, onclose() {} });
    await userEvent.type(screen.getByLabelText('Name'), ' 2');
    await press('Save group');
    await vi.waitFor(() => expect(put).toHaveBeenCalled());
    expect(put.mock.calls[0]?.[0]).toMatchObject({ name: 'Garden 2', zoneIds });
  });

  it('changes zones, and keeps those that are gone at the moment', async () => {
    const zoneIds = ['a.main', 'a.zone2', 'c.main'];
    house.update(household({ groups: [{ id: 'g', name: 'Cooking', icon: 'Kitchen', zoneIds }] }));
    const put = vi.fn((_body: unknown) => json(200, {}));
    fakeServer({ 'PUT /api/v1/groups/g': put });
    render(EntryDialog, { entry: house.groupEntries[0], onclose: () => {} });
    await userEvent.click(screen.getByRole('checkbox', { name: 'Kitchen' }));
    await press('Save group');
    await vi.waitFor(() => expect(put).toHaveBeenCalled());
    expect(put.mock.calls[0]?.[0]).toMatchObject({ zoneIds: ['a.main', 'c.main'] });
  });
});

describe('ZoneSettings', () => {
  it('saves only what changed', async () => {
    const patch = vi.fn((_body: unknown) => json(200, {}));
    fakeServer({ 'PATCH /api/v1/zones/a.zone2': patch });
    const zone = house.zone('a.zone2');
    if (!zone) throw new Error('no zone');
    render(ZoneSettings, { zone });
    const name = screen.getByLabelText('Name');
    await userEvent.type(name, '{Enter}');
    expect(patch).not.toHaveBeenCalled();
    await userEvent.type(name, ' 2{Enter}');
    await userEvent.click(screen.getByRole('switch', { name: 'Do not disturb' }));
    expect(patch.mock.calls.map(([body]) => body)).toEqual([
      { name: 'Kitchen 2' },
      { doNotDisturb: true },
    ]);
  });

  it('keeps what the person types while it saves, and a name that was not saved', async () => {
    let answer = (_: Response) => {};
    fakeServer({ 'PATCH /api/v1/zones/a.zone2': () => new Promise((resolve) => (answer = resolve)) as never });
    render(ZoneSettings, { zone: house.zone('a.zone2')! });
    const name = screen.getByLabelText('Name');
    await userEvent.type(name, ' 2{Enter}');
    await userEvent.type(name, ' b');
    answer(json(200, {}));
    await new Promise((done) => setTimeout(done, 20));
    expect(name).toHaveValue('Kitchen 2 b');
    const sent = fakeServer({});
    await userEvent.type(name, '{Enter}');
    await vi.waitFor(() => expect(sent).toHaveBeenCalledOnce());
    await new Promise((done) => setTimeout(done, 20));
    expect(name).toHaveValue('Kitchen 2 b');
    await userEvent.type(name, '{Enter}'); // Another try
    expect(sent).toHaveBeenCalledTimes(2);
  });
});

it('closes no other dialog when a late answer comes', async () => {
  let answer = () => {};
  const onsave = () => new Promise<void>((resolve) => (answer = resolve));
  const onclose = vi.fn();
  const { unmount } = render(FieldDialog, { title: 'Add receiver', label: 'Address', action: 'Add', onsave, onclose });
  await userEvent.type(screen.getByLabelText('Address'), '10.0.0.1{Enter}');
  unmount(); // After Cancel
  answer();
  await new Promise((done) => setTimeout(done, 20));
  expect(onclose).not.toHaveBeenCalled();
});

it('removes the receiver that the question named, also after Back', async () => {
  const [a, b] = ['a', 'b'].map(() => vi.fn(() => new Response(null, { status: 204 })));
  fakeServer({ 'DELETE /api/v1/receivers/a': a!, 'DELETE /api/v1/receivers/b': b! });
  const { rerender } = render(Receiver, { params: { id: 'a' } });
  await press('Remove receiver');
  await rerender({ params: { id: 'b' } });
  questions.answer('remove');
  await vi.waitFor(() => expect(a).toHaveBeenCalled());
  expect(b).not.toHaveBeenCalled();
});

describe('FolderDialog', () => {
  it('opens a typed path before it uses it', async () => {
    const folders = vi.fn(() => json(200, { path: '/srv', name: 'srv', parent: '/', directories: [] }));
    fakeServer({ 'GET /api/v1/library/directories': folders });
    const onsave = vi.fn(async () => {});
    const onclose = vi.fn();
    render(FolderDialog, { title: 'Add folder', onsave, onclose });
    const path = screen.getByLabelText('Folder path');
    await vi.waitFor(() => expect(path).toHaveValue('/srv'));
    await userEvent.type(path, '/');
    await press('Open folder');
    expect(onsave).not.toHaveBeenCalled();
    await press('Use srv');
    expect(onsave).toHaveBeenCalledWith('/srv');
    await vi.waitFor(() => expect(onclose).toHaveBeenCalled());
  });

  it('uses the right one of two folders whose names look alike', async () => {
    const paths = ['/srv/\ufffde9', '/srv/\ufffde8'];
    const answers = [
      { path: '/srv', name: 'srv', parent: '/', directories: paths.map((path) => ({ name: '\u00e9', path })) },
      { path: paths[1], name: '\u00e9', parent: '/srv', directories: [] },
    ];
    const asked = fakeServer({ 'GET /api/v1/library/directories': () => json(200, answers.shift()) });
    const onsave = vi.fn(async () => {});
    render(FolderDialog, { title: 'Add folder', onsave, onclose() {} });
    await userEvent.click((await screen.findAllByRole('button', { name: '\u00e9' }))[1]!);
    await press('Use \u00e9');
    expect(new URL(asked.mock.lastCall![0].url).searchParams.get('path')).toBe(paths[1]);
    expect(onsave).toHaveBeenCalledWith(paths[1]);
  });

  it('uses a folder whose name ends with a space', async () => {
    const path = '/srv/Music ';
    fakeServer({
      'GET /api/v1/library/directories': () => json(200, { path, parent: '/srv', directories: [] }),
    });
    const onsave = vi.fn(async () => {});
    render(FolderDialog, { title: 'Add folder', onsave, onclose() {} });
    const field = screen.getByLabelText('Folder path');
    await vi.waitFor(() => expect(field).toHaveValue(path));
    await press(/^Use Music/);
    expect(onsave).toHaveBeenCalledWith(path);
  });
});
