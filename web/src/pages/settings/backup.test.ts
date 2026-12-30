import { render, screen } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { fakeServer, fakeUploads, json } from '../../test/fakes';
import { questions } from '$lib/questions.svelte';
import { toasts } from '$lib/toasts.svelte';
import ToastList from '$lib/ui/ToastList.svelte';
import { fileSize } from './backup';
import Backup from './Backup.svelte';
import { restore } from './restore.svelte';
import RestoreDialog from './RestoreDialog.svelte';

const copy = { name: 'before-restore-1.zip', size: 1_234_567, createdAt: '2026-01-01T12:00:00Z' };
const result = (warnings: string[] = []) =>
  json(200, { createdAt: copy.createdAt, copy: copy.name, warnings });

beforeEach(() => {
  toasts.clear();
  restore.warnings = [];
  fakeServer({ 'GET /api/v1/backup/copies': () => json(200, { items: [copy] }) });
});

describe('Backup', () => {
  it('asks before it replaces everything', async () => {
    const uploads = fakeUploads({ 'POST /api/v1/backup/restore': () => result() });
    render(Backup);
    const file = new File(['zip'], 'yamusi.zip');
    await userEvent.upload(screen.getByLabelText('Backup file'), file);
    await vi.waitFor(() => expect(questions.current?.title).toBe('Restore yamusi.zip?'));
    questions.answer(null);
    await userEvent.upload(screen.getByLabelText('Backup file'), file);
    expect(uploads).not.toHaveBeenCalled();
    await vi.waitFor(() => expect(questions.current).not.toBeNull());
    questions.answer('restore');
    await vi.waitFor(() => expect(toasts.items.at(-1)?.text).toBe('Backup restored'));
    expect(uploads).toHaveBeenCalledExactlyOnceWith('POST /api/v1/backup/restore', file);
  });

  it('restores a copy, and tells what is not complete', async () => {
    fakeUploads({
      'POST /api/v1/backup/copies/before-restore-1.zip/restore': () => result(['A folder is gone.']),
    });
    render(RestoreDialog); // App has it.
    render(Backup);
    await userEvent.click(await screen.findByRole('button', { name: /1.2 MB/ }));
    await vi.waitFor(() => expect(questions.current).not.toBeNull());
    questions.answer('restore');
    expect(await screen.findByRole('dialog', { name: 'Restored with problems' })).toHaveTextContent(
      'A folder is gone.',
    );
  });

  it.each([
    [['A folder is gone.'], 'Restored with problems'],
    [[], 'Backup restored'],
  ])('tells how it went after people left the page: %s', async (warnings, text) => {
    let answer = (_: Response) => {};
    const answered = new Promise<Response>((resolve) => (answer = resolve));
    fakeUploads({ 'POST /api/v1/backup/copies/before-restore-1.zip/restore': () => answered });
    render(RestoreDialog);
    render(ToastList, { toasts });
    const { unmount } = render(Backup);
    await userEvent.click(await screen.findByRole('button', { name: /1.2 MB/ }));
    await vi.waitFor(() => expect(questions.current).not.toBeNull());
    questions.answer('restore');
    expect(await screen.findByText('Restoring…')).toBeVisible();
    unmount();
    answer(result(warnings));
    expect(await screen.findByText(text)).toBeVisible();
  });
});

it('writes sizes that fit', () => {
  expect([10, 5400, 999_600, 1_234_567, 25_000_000, 2_500_000_000].map(fileSize)).toEqual([
    '1 KB',
    '5 KB',
    '1.0 MB',
    '1.2 MB',
    '25 MB',
    '2.5 GB',
  ]);
});
