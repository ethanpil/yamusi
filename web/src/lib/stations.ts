// Radio stations: saved ones, and those that a search found.
import { isolated } from './bidi';
import { actions } from './actions.svelte';
import { api, call } from './api/client';
import type { Stream } from './api/types';
import { player } from './player.svelte';
import { questions } from './questions.svelte';
import { toasts } from './toasts.svelte';

/** A saved station or a search result. */
export interface AnyStation {
  id: string;
  name: string;
  artUrl?: string;
  /** What the search calls a saved station. */
  foundId?: string;
  /** What a search result is saved as. */
  savedId?: string;
}

/** Whether this ID comes from the search. The station can play without being saved. */
export function isFound(stationId: string | undefined): stationId is string {
  return !!stationId?.startsWith('rb-');
}

export function playStation({ id, savedId, name }: AnyStation): Promise<boolean> {
  return actions.play({ kind: 'station', id: savedId ?? id, title: name });
}

/** What the selected zones hear, if it is this station. */
export function hearing({ id, foundId, savedId }: AnyStation): Stream | undefined {
  return player.streams.find(
    ({ now: { stationId } }) => stationId && [id, foundId, savedId].includes(stationId),
  );
}

/** Saves a search result. */
export function saveStation(foundId: string): Promise<boolean> {
  return send(call(api.POST('/api/v1/stations', { body: { foundId } })));
}

/** Asks first, because the name and the place that people gave it are lost. */
export async function deleteStation({ id, name }: { id: string; name: string }): Promise<boolean> {
  const answer = await questions.ask({
    title: `Delete ${isolated(name)}?`,
    body: "This can't be undone.",
    options: [{ id: 'delete', label: 'Delete station' }],
  });
  if (!answer) return false;
  return send(call(api.DELETE('/api/v1/stations/{id}', { params: { path: { id } } })));
}

/** Shows why it failed, and returns whether it worked. */
async function send(request: Promise<unknown>): Promise<boolean> {
  try {
    await request;
    return true;
  } catch (error) {
    toasts.error(error);
    return false;
  }
}
