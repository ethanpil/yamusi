import { createRawSnippet } from 'svelte';

/** A snippet with fixed HTML, which must have one root element. */
export const html = (markup: string) => createRawSnippet(() => ({ render: () => markup }));
