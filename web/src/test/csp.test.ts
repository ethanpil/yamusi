import { expect, it } from 'vitest';

const sources = import.meta.glob<string>('../**/*.svelte', {
  eager: true,
  query: '?raw',
  import: 'default',
});

// The server's Content-Security-Policy blocks these silently in browsers, and jsdom doesn't notice.
// Dynamic ones, such as style="width: {x}px" and style:width, are fine, because Svelte sets them
// from code.
it('has no static style attributes', () => {
  expect(Object.keys(sources).length).toBeGreaterThan(10);
  const offenders = Object.entries(sources)
    .filter(([, source]) => /\sstyle=(["'])[^"'{]*\1/.test(source))
    .map(([file]) => file);
  expect(offenders).toEqual([]);
});
