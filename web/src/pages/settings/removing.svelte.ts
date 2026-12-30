import { SvelteSet } from 'svelte/reactivity';

/** The music folders that this tab is removing. It can take a minute, and the page can close. */
export const removing = new SvelteSet<string>();
