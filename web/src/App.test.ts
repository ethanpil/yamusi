import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import App from './App.svelte';
import { questions } from './lib/questions.svelte';
import { router } from './lib/router.svelte';
import { session } from './lib/session.svelte';
import { toasts } from './lib/toasts.svelte';
import { restore } from './pages/settings/restore.svelte';
import { FakeEventSource, fakeServer, json } from './test/fakes';

const password = 'correct horse';

/** A server with a password and one login. */
function protectedServer({ keepsLogin = true } = {}) {
  let authenticated = false;
  return fakeServer({
    'GET /api/v1/session': () => json(200, { passwordSet: true, authenticated, version: '0.1.0' }),
    'POST /api/v1/login': (body) => {
      if ((body as { password: string }).password !== password) {
        return json(401, { title: 'Unauthorized' });
      }
      authenticated = keepsLogin;
      return new Response(null, { status: 204 });
    },
    'POST /api/v1/logout': () => {
      authenticated = false;
      return new Response(null, { status: 204 });
    },
  });
}

async function logIn(text: string) {
  const field = await screen.findByLabelText('Password');
  await userEvent.clear(field);
  await userEvent.type(field, text);
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
}

describe('App', () => {
  beforeEach(() => {
    session.status = 'loading';
    router.go('/', { replace: true });
    FakeEventSource.install();
  });

  it('opens the start page and live updates when there is no password', async () => {
    fakeServer({
      'GET /api/v1/session': () =>
        json(200, { passwordSet: false, authenticated: false, version: '0.1.0' }),
    });
    render(App);
    expect(await screen.findByRole('heading', { name: 'Home' })).toBeVisible();
    expect(location.pathname).toBe('/');
    expect(FakeEventSource.last.url).toBe('/api/v1/events');
    await userEvent.click(screen.getByRole('link', { name: 'Settings' }));
    expect(await screen.findByRole('heading', { name: 'Settings' })).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Sign out' })).toBeNull();
  });

  it('asks for the password, rejects a wrong one, then opens and logs out', async () => {
    protectedServer();
    render(App);
    await logIn('wrong');
    expect(await screen.findByText("Wrong password. Try again.")).toBeVisible();
    expect(screen.getByLabelText('Password')).toHaveFocus();
    expect(FakeEventSource.all).toHaveLength(0);

    await logIn(password);
    await userEvent.click(await screen.findByRole('link', { name: 'Settings' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Sign out' }));
    expect(await screen.findByLabelText('Password')).toBeVisible();
    expect(FakeEventSource.last.closed).toBe(true);
  });

  it('explains blocked cookies', async () => {
    protectedServer({ keepsLogin: false });
    render(App);
    await logIn(password);
    expect(await screen.findByText(/Allow cookies/)).toBeVisible();
  });

  it('offers another try when the server is down', async () => {
    fakeServer({});
    render(App);
    expect(await screen.findByRole('heading', { name: "Can't reach yamusi" })).toBeVisible();
    protectedServer();
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByLabelText('Password')).toBeVisible();
  });

  it('says why the server refuses, instead of that it is down', async () => {
    const detail = "Yamusi doesn't know this address. Open its IP address instead.";
    fakeServer({ 'GET /api/v1/session': () => json(403, { title: 'Forbidden', detail }) });
    render(App);
    expect(await screen.findByRole('heading', { name: "Can't open yamusi" })).toBeVisible();
    expect(screen.getByText(detail)).toBeVisible();
    expect(screen.queryByText(/Check that the server is on/)).toBeNull();

    // The server stops: the reason no longer applies.
    fakeServer({});
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('heading', { name: "Can't reach yamusi" })).toBeVisible();
    expect(screen.queryByText(detail)).toBeNull();
  });

  it('returns to the login page when the login runs out', async () => {
    const info = { passwordSet: true, authenticated: true, version: '0.1.0' };
    fakeServer({ 'GET /api/v1/session': () => json(200, info) });
    render(App);
    await screen.findByRole('heading', { name: 'Home' });
    info.authenticated = false;
    FakeEventSource.last.onerror?.();
    expect(await screen.findByLabelText('Password')).toBeVisible();
  });

  it('notices an update of the server', async () => {
    const info = { passwordSet: false, authenticated: false, version: '0.1.0' };
    session.version = '';
    fakeServer({ 'GET /api/v1/session': () => json(200, info) });
    const { unmount } = render(App);
    await screen.findByRole('heading', { name: 'Home' });
    FakeEventSource.last.onopen?.();
    const again = async () => {
      window.dispatchEvent(new Event('online'));
      FakeEventSource.last.onopen?.();
      await new Promise((done) => setTimeout(done, 20));
    };
    await again();
    expect(session.outdated).toBe(false);
    info.version = '0.2.0';
    await again();
    expect(session.outdated).toBe(true);
    unmount();
    session.outdated = false;
  });

  it('forgets messages from before the sign-in', async () => {
    protectedServer();
    render(App);
    await screen.findByLabelText('Password');
    toasts.show('Sign in to yamusi first.');
    await logIn(password);
    await screen.findByRole('heading', { name: 'Home' });
    expect(screen.queryByText('Sign in to yamusi first.')).toBeNull();
  });

  it.each([
    ['/settings/', '/settings'],
    ['//settings//password/?a=1', '/settings/password?a=1'],
    ['/library/', '/library/albums'],
  ])('corrects the address %s', async (typed, want) => {
    fakeServer({
      'GET /api/v1/session': () =>
        json(200, { passwordSet: false, authenticated: false, version: '0.1.0' }),
    });
    render(App);
    await screen.findByRole('heading', { name: 'Home' });
    history.replaceState(null, '', location.origin + typed);
    window.dispatchEvent(new PopStateEvent('popstate'));
    await expect.poll(() => location.pathname + location.search).toBe(want);
    expect(screen.queryByText('Page not found')).toBeNull();
  });

  it('shows questions and returns the answer', async () => {
    fakeServer({
      'GET /api/v1/session': () =>
        json(200, { passwordSet: false, authenticated: false, version: '0.1.0' }),
    });
    render(App);
    await screen.findByRole('heading', { name: 'Home' });
    const answered = vi.fn();
    void questions
      .ask({
        title: 'Play to every zone on all devices?',
        body: 'Your controls will affect them.',
        options: [{ id: 'all', label: 'Yes, everywhere' }],
      })
      .then(answered);
    await userEvent.click(await screen.findByRole('button', { name: 'Yes, everywhere' }));
    expect(answered).toHaveBeenCalledExactlyOnceWith('all');
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('shows on every page what a restore left out', async () => {
    fakeServer({
      'GET /api/v1/session': () =>
        json(200, { passwordSet: false, authenticated: false, version: '0.1.0' }),
    });
    render(App);
    await screen.findByRole('heading', { name: 'Home' });
    restore.warnings = ['A folder is gone.'];
    expect(await screen.findByRole('dialog', { name: 'Restored with problems' })).toHaveTextContent('A folder is gone.');
    await userEvent.click(screen.getByRole('button', { name: 'Close' }));
    expect(screen.queryByRole('dialog')).toBeNull();
  });
});
