/**
 * Sends one request at a time for each key, and skips those that a newer one made pointless. For
 * sliders, which change much faster than receivers. The newest one is always sent.
 */
export function latest(): (key: string, send: () => Promise<unknown>) => void {
  const waiting = new Map<string, (() => Promise<unknown>) | null>();
  return (key, send) => {
    if (waiting.has(key)) {
      waiting.set(key, send);
      return;
    }
    void (async () => {
      for (let next: typeof send | null | undefined = send; next; next = waiting.get(key)) {
        waiting.set(key, null);
        await next().catch(() => {});
      }
      waiting.delete(key);
    })();
  };
}
