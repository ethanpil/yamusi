// What the page of the receiver test says.
import type { ReceiverTest, TestResult } from '$lib/api/types';
import { hasIsolated, isolated } from '$lib/bidi';
import { count, facts } from '$lib/format';
import { moment } from './backup';

/** What the test does right now, such as "Living room: Pause…". */
export function stepText({ state, current }: ReceiverTest): string {
  if (state === 'preparing') return 'Stopping the music…';
  if (state === 'restoring') return 'Restoring the receivers…';
  if (!current) return 'Starting the test…';
  // The names of two receivers are isolated already.
  const receiver = hasIsolated(current.receiver) ? current.receiver : isolated(current.receiver);
  return `${receiver}: ${current.test}…`;
}

const having = ({ results }: ReceiverTest, outcome: TestResult['outcome']) =>
  results.filter((result) => result.outcome === outcome).length;

/** How the test ended. */
export function endText(test: ReceiverTest): string {
  switch (test.outcome) {
    case 'passed':
      return having(test, 'skipped') ? 'No tests failed' : 'All tests passed';
    case 'problems': {
      // Without a failure, it is a receiver that didn't answer or was linked.
      const failed = having(test, 'failed');
      return failed ? `${count(failed, 'test')} failed` : 'Not all receivers were tested';
    }
    case 'stopped':
      return 'Test stopped';
    default:
      return 'Test failed';
  }
}

/** When it ended, and how many tests passed or didn't run. The failures are only here if endText doesn't have them. */
export function endDetail(test: ReceiverTest): string {
  const [passed, failed, skipped] = [having(test, 'passed'), having(test, 'failed'), having(test, 'skipped')];
  return facts(
    test.endedAt && moment(test.endedAt),
    passed && `${passed} passed`,
    failed && test.outcome !== 'problems' && `${failed} failed`,
    skipped && `${skipped} skipped`,
  );
}

/** The results of each receiver, or of two that were linked, in the order in which they came up first. */
export function byReceiver(results: TestResult[]): { receiver: string; results: TestResult[] }[] {
  const groups = new Map<string, TestResult[]>();
  for (const result of results) {
    groups.set(result.receiver, [...(groups.get(result.receiver) ?? []), result]);
  }
  return [...groups].map(([receiver, results]) => ({ receiver, results }));
}
