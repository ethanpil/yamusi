import type { UnreadableSong } from '$lib/api/types';
import { isolatedPath } from '$lib/bidi';
import { facts } from '$lib/format';
import { ago } from './ago';

const reasons: Record<UnreadableSong['reason'], string> = {
  damaged: 'Damaged or not audio',
  empty: 'Empty file',
  permission: 'No permission to read it',
  slow: 'Took too long',
  waiting: 'Not checked yet',
  failed: 'Disk or share error',
};

/** Why a file couldn't be read, and when yamusi tried, such as "Empty file · 3 hours ago". */
export function whyUnread({ reason, triedAt }: UnreadableSong, now: number): string {
  // A newer server can have more reasons, until the page loads again.
  return facts(reasons[reason] ?? "Can't be read", ago(Date.parse(triedAt), now));
}

/** Where the file is: the music folder, and the path of the folder in it. */
export function placeOf({ sourceName, folder }: UnreadableSong): string {
  return facts(sourceName, isolatedPath(folder));
}
