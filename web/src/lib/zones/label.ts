import type { Selection } from '../selection.svelte';

/** For the button that opens the zones on phones, such as "Zones: Cooking" or "3 zones: Den + …". */
export function zonesLabel(selection: Selection): string {
  return `${selection.listed ? `${selection.listed} zones` : 'Zones'}: ${selection.title}`;
}
