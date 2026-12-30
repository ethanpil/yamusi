import type { ScanProgress } from '$lib/api/types';
import { count, facts } from '$lib/format';
import { ago } from './ago';

/** What the scan does or did, such as "Scanning library… 120 of 4,000 files". */
export function scanText(scan: ScanProgress, now: number): string {
  if (scan.running) {
    if (!scan.total) return 'Counting files…';
    return `Scanning library… ${scan.checked.toLocaleString('en-US')} of ${count(scan.total, 'file')}`;
  }
  if (!scan.finishedAt) return 'Not scanned yet';
  const changes = [
    scan.added && `${scan.added.toLocaleString('en-US')} added`,
    scan.updated && `${scan.updated.toLocaleString('en-US')} updated`,
    scan.removed && `${scan.removed.toLocaleString('en-US')} removed`,
  ];
  return facts(`Scanned ${ago(Date.parse(scan.finishedAt), now)}`, ...changes);
}
