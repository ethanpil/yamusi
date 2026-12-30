import type { Component } from 'svelte';
import { match, type Params } from '$lib/router.svelte';
import Settings from './Settings.svelte';

export interface Page {
  /** The address, such as /albums/:id. The page gets the named parts as the params prop. */
  path: string;
  component: Component<{ params: Params }>;
  /** The name in the navigation. Pages without one are reached from other pages. */
  nav?: string;
}

/** Every page. The first one is the start page. */
export const pages: [Page, ...Page[]] = [
  { path: '/settings', component: Settings as Page['component'], nav: 'Settings' },
];

export function findPage(path: string): { page: Page; params: Params } | null {
  for (const page of pages) {
    const params = match(page.path, path);
    if (params) return { page, params };
  }
  return null;
}
