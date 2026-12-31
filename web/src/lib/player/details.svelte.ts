import { api, call } from '../api/client';
import type { Track } from '../api/types';
import { player } from '../player.svelte';
import { resource } from '../resource.svelte';

/**
 * The song in the selected zones with what the live state leaves out: its format, its artist's address, and its
 * heart. Call it while a component starts.
 */
export function playingTrack(): { readonly current: Track | null } {
  const id = $derived(player.stream?.now.trackId);
  const details = resource(async (): Promise<Track | null> => {
    if (!id) return null;
    return call(api.GET('/api/v1/library/tracks/{id}', { params: { path: { id } } })).catch(() => null);
  }, ['library', 'favorites']);
  return {
    get current() {
      return details.data?.id === id ? details.data : null;
    },
  };
}
