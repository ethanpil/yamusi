import { afterEach, describe, expect, it } from 'vitest';
import { Questions } from './questions.svelte';
import { theme } from './theme.svelte';
import { Toasts } from './toasts.svelte';

describe('Questions', () => {
  const question = (title: string) => ({ title, body: '', options: [{ id: 'yes', label: 'Yes' }] });

  it('asks one at a time and gives each answer to its asker', async () => {
    const questions = new Questions();
    const first = questions.ask(question('first'));
    const second = questions.ask(question('second'));
    expect(questions.current?.title).toBe('first');
    questions.answer('yes');
    expect(questions.current?.title).toBe('second');
    questions.answer(null);
    expect(questions.current).toBeNull();
    await expect(Promise.all([first, second])).resolves.toEqual(['yes', null]);
  });

  it('asks the same question once, for the newest request', async () => {
    const questions = new Questions();
    const first = questions.ask(question('first'));
    const again = questions.ask(question('first'));
    expect(await first).toBeNull();
    questions.answer('yes');
    expect(await again).toBe('yes');
    expect(questions.current).toBeNull();
  });
});

describe('Toasts', () => {
  it('keeps the newest three', () => {
    const toasts = new Toasts();
    for (const text of ['a', 'b', 'c', 'd']) toasts.show(text);
    expect(toasts.items.map((t) => t.text)).toEqual(['b', 'c', 'd']);
  });

  it('shows the message of an error', () => {
    const toasts = new Toasts();
    toasts.error(new Error('No receiver'));
    expect(toasts.items[0]).toMatchObject({ text: 'No receiver', tone: 'error' });
    toasts.error(new Error('No receiver'));
    expect(toasts.items).toHaveLength(1); // The same words twice help nobody.
  });
});

describe('theme', () => {
  afterEach(() => theme.set('system'));

  it('overrides the OS, remembers it, and goes back', () => {
    theme.set('light');
    expect(document.documentElement.dataset.theme).toBe('light');
    expect(localStorage.getItem('yamusi-theme')).toBe('light');
    theme.set('system');
    expect(document.documentElement).not.toHaveAttribute('data-theme');
    expect(localStorage.getItem('yamusi-theme')).toBeNull();
  });

  it('remembers the color scheme beside it, and goes back', () => {
    theme.set('dark');
    theme.setScheme('blue');
    expect(document.documentElement.dataset).toMatchObject({ theme: 'dark', scheme: 'blue' });
    expect(localStorage.getItem('yamusi-scheme')).toBe('blue');
    theme.setScheme('magenta');
    expect(document.documentElement).not.toHaveAttribute('data-scheme');
    expect(localStorage.getItem('yamusi-scheme')).toBeNull();
  });
});
