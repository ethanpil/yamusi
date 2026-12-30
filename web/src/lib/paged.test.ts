import { describe, expect, it, vi } from 'vitest';
import { Paged, pageSize } from './paged.svelte';

function numbers(total = 1000) {
  let shift = 0;
  const load = vi.fn(async ({ offset, limit }: { offset: number; limit: number }) => ({
    items: Array.from({ length: Math.min(limit, total - offset) }, (_, i) => offset + i + shift),
    total,
  }));
  return { load, list: new Paged(load), change: () => (shift = 5000) };
}

describe('Paged', () => {
  it('loads only the pages it needs, once', async () => {
    const { list, load } = numbers();
    list.need(0, 0);
    list.need(0, 0);
    await vi.waitFor(() => expect(list.total).toBe(1000));
    list.need(pageSize * 5 - 1, pageSize * 5);
    await vi.waitFor(() => expect(list.at(500)).toBe(500));
    expect(load).toHaveBeenCalledTimes(3);
    expect(list.at(200)).toBeUndefined();
  });

  it('keeps old items until the new ones are here', async () => {
    const { list, change } = numbers();
    list.need(0, 0);
    await vi.waitFor(() => expect(list.at(1)).toBe(1));
    change();
    list.reload();
    list.need(0, 0);
    expect(list.at(1)).toBe(1);
    await vi.waitFor(() => expect(list.at(1)).toBe(5001));
  });

  it('forgets pages that are far away', async () => {
    const { list } = numbers(100_000);
    list.need(0, 0);
    await vi.waitFor(() => expect(list.total).toBe(100_000));
    list.need(50_000, 58_000);
    await vi.waitFor(() => expect(list.at(54_000)).toBe(54_000));
    list.need(54_000, 54_010);
    expect(list.at(0)).toBeUndefined();
    expect(list.at(54_000)).toBe(54_000);
  });

  it('says why it failed, and tries again', async () => {
    const { list, load } = numbers();
    load.mockRejectedValueOnce(new Error('No answer'));
    list.need(0, 0);
    await vi.waitFor(() => expect(list.problem).toBe('No answer'));
    list.retry();
    list.need(0, 0);
    await vi.waitFor(() => expect(list.at(0)).toBe(0));
    expect(list.problem).toBe('');
  });

  it('keeps the failure of one page while another one loads', async () => {
    const { list, load } = numbers();
    list.need(0, 0);
    await vi.waitFor(() => expect(list.total).toBe(1000));
    load.mockRejectedValueOnce(new Error('No answer'));
    list.need(pageSize, pageSize * 3 - 1);
    await vi.waitFor(() => expect(list.at(pageSize * 2)).toBe(pageSize * 2));
    expect(list.at(pageSize)).toBeUndefined();
    expect(list.problem).toBe('No answer');
    list.need(pageSize * 2, pageSize * 2); // Scrolled on.
    expect(list.problem).toBe('');
    list.need(pageSize, pageSize);
    await vi.waitFor(() => expect(list.at(pageSize)).toBe(pageSize));
    expect(list.problem).toBe('');
  });
});
