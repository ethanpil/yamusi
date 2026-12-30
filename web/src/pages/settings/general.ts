import { api, call } from '$lib/api/client';
import type { Settings } from '$lib/api/types';

/** Changes some of the general settings, and leaves what someone else changed meanwhile. */
export async function changeSettings(change: Partial<Settings>): Promise<void> {
  const now = await call(api.GET('/api/v1/settings'));
  await call(api.PUT('/api/v1/settings', { body: { ...now, ...change } }));
}
