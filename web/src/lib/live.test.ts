import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { FakeEventSource } from '../test/fakes';
import { Live, retryDelay } from './live.svelte';

describe('Live', () => {
  const onFailure = vi.fn();
  let live: Live;

  beforeEach(() => {
    vi.useFakeTimers();
    FakeEventSource.install();
    onFailure.mockReset();
    live = new Live('/events', onFailure);
  });

  afterEach(() => {
    live.stop();
    vi.useRealTimers();
  });

  function hide(hidden: boolean) {
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(hidden);
    document.dispatchEvent(new Event('visibilitychange'));
  }

  it('delivers events to handlers added before and after it starts', () => {
    const early = vi.fn();
    const late = vi.fn();
    live.on('state', early);
    live.start();
    live.on('changed', late);
    FakeEventSource.last.send('state', { streams: [] });
    FakeEventSource.last.send('changed', { topic: 'playlists' });
    expect(early).toHaveBeenCalledExactlyOnceWith({ streams: [] });
    expect(late).toHaveBeenCalledExactlyOnceWith({ topic: 'playlists' });
  });

  it('tells about changes of a topic, and after a gap, because the server repeats none', () => {
    const handler = vi.fn();
    const off = live.onChanged(['library'], handler);
    live.start();
    FakeEventSource.last.onopen?.();
    expect(handler).not.toHaveBeenCalled(); // Nothing was missed yet.
    FakeEventSource.last.send('changed', { topic: 'tokens' });
    expect(handler).not.toHaveBeenCalled();
    FakeEventSource.last.send('changed', { topic: 'library' });
    expect(handler).toHaveBeenCalledTimes(1);

    FakeEventSource.last.onerror?.();
    vi.advanceTimersByTime(1000);
    FakeEventSource.last.onopen?.();
    expect(handler).toHaveBeenCalledTimes(2);

    off();
    FakeEventSource.last.onerror?.();
    vi.advanceTimersByTime(1000);
    FakeEventSource.last.onopen?.();
    expect(handler).toHaveBeenCalledTimes(2);
  });

  it('tells about changes after the first connection failed', () => {
    const handler = vi.fn();
    live.onChanged(['library'], handler);
    live.start();
    FakeEventSource.last.onerror?.();
    window.dispatchEvent(new Event('online'));
    FakeEventSource.last.onopen?.();
    expect(handler).toHaveBeenCalledOnce();
  });

  it('tells once when a connection ends', () => {
    const handler = vi.fn();
    live.onLost(handler);
    live.start();
    FakeEventSource.last.onopen?.();
    expect(handler).not.toHaveBeenCalled();
    FakeEventSource.last.onerror?.();
    live.stop();
    expect(handler).toHaveBeenCalledOnce();
  });

  it('stops delivering to a removed handler', () => {
    const handler = vi.fn();
    const off = live.on('state', handler);
    live.start();
    off();
    FakeEventSource.last.send('state', {});
    expect(handler).not.toHaveBeenCalled();
  });

  it('reconnects after a failure, waits longer each time, and keeps its handlers', () => {
    const handler = vi.fn();
    live.on('state', handler);
    live.start();
    FakeEventSource.last.onopen?.();
    expect(live.status).toBe('open');

    FakeEventSource.last.onerror?.();
    expect(live.status).toBe('lost');
    expect(onFailure).toHaveBeenCalledOnce();
    expect(FakeEventSource.last.closed).toBe(true);
    vi.advanceTimersByTime(999);
    expect(FakeEventSource.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeEventSource.all).toHaveLength(2);

    FakeEventSource.last.onerror?.();
    vi.advanceTimersByTime(1999);
    expect(FakeEventSource.all).toHaveLength(2);
    vi.advanceTimersByTime(1);
    expect(FakeEventSource.all).toHaveLength(3);

    FakeEventSource.last.onopen?.();
    FakeEventSource.last.send('state', 1);
    expect(live.status).toBe('open');
    expect(handler).toHaveBeenCalledExactlyOnceWith(1);
  });

  it('retries at once when the network returns', () => {
    live.start();
    FakeEventSource.last.onerror?.();
    window.dispatchEvent(new Event('online'));
    expect(FakeEventSource.all).toHaveLength(2);
    vi.advanceTimersByTime(60_000);
    expect(FakeEventSource.all).toHaveLength(2); // The planned retry is gone.
  });

  it('disconnects in a page hidden for a minute and connects when it shows again', () => {
    live.start();
    FakeEventSource.last.onopen?.();
    hide(true);
    vi.advanceTimersByTime(59_000);
    expect(FakeEventSource.last.closed).toBe(false);
    vi.advanceTimersByTime(1000);
    expect(FakeEventSource.last.closed).toBe(true);
    hide(false);
    expect(FakeEventSource.all).toHaveLength(2);
  });

  it('keeps the connection of a page hidden briefly', () => {
    live.start();
    FakeEventSource.last.onopen?.();
    hide(true);
    vi.advanceTimersByTime(5000);
    hide(false);
    vi.advanceTimersByTime(120_000);
    expect(FakeEventSource.all).toHaveLength(1);
    expect(FakeEventSource.last.closed).toBe(false);
  });

  it('waits until a page hidden for a minute shows before it connects', () => {
    live.start();
    FakeEventSource.last.onopen?.();
    hide(true);
    vi.advanceTimersByTime(60_000);
    window.dispatchEvent(new Event('online'));
    vi.advanceTimersByTime(60_000);
    expect(FakeEventSource.all).toHaveLength(1);
    hide(false);
    expect(FakeEventSource.all).toHaveLength(2);
  });

  it('still reconnects in a page hidden briefly', () => {
    live.start();
    hide(true);
    vi.advanceTimersByTime(5000);
    window.dispatchEvent(new Event('online'));
    expect(FakeEventSource.all).toHaveLength(2);
    vi.advanceTimersByTime(55_000);
    expect(FakeEventSource.last.closed).toBe(true);
  });

  it('disconnects after a minute when it starts in a hidden page', () => {
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    live.start();
    FakeEventSource.last.onopen?.();
    vi.advanceTimersByTime(59_000);
    expect(FakeEventSource.last.closed).toBe(false);
    vi.advanceTimersByTime(1000);
    expect(FakeEventSource.last.closed).toBe(true);
    hide(false);
    expect(FakeEventSource.all).toHaveLength(2);
  });

  it('keeps its connection when a page that opened hidden shows soon', () => {
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    live.start();
    vi.advanceTimersByTime(5000);
    hide(false);
    vi.advanceTimersByTime(120_000);
    expect(FakeEventSource.all).toHaveLength(1);
    expect(FakeEventSource.last.closed).toBe(false);
  });

  it('stays closed after stop', () => {
    live.start();
    FakeEventSource.last.onerror?.();
    live.stop();
    vi.advanceTimersByTime(60_000);
    window.dispatchEvent(new Event('online'));
    expect(FakeEventSource.all).toHaveLength(1);
    expect(live.status).toBe('idle');
  });

  it('limits the wait to 15 seconds', () => {
    expect([0, 1, 3, 4, 50].map(retryDelay)).toEqual([1000, 2000, 8000, 15_000, 15_000]);
  });
});
