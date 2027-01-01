// Applies the saved theme and color scheme before the first paint, so the page doesn't flash. The app's
// src/lib/theme.svelte.ts writes these keys. A separate file, because the Content-Security-Policy
// forbids inline scripts.
try {
  const theme = localStorage.getItem('yamusi-theme');
  const scheme = localStorage.getItem('yamusi-scheme');
  // The bar above the app has the color of the page, see --panel in app.css and schemes.css. In the
  // light theme, it is white in all of them.
  const bars = {
    magenta: '#251a22',
    purple: '#211b28',
    blue: '#161e2b',
    teal: '#0f2223',
    green: '#162118',
    yellow: '#251d05',
    orange: '#291a0d',
    gray: '#171717',
  };
  const { dataset } = document.documentElement;
  const chosen = theme === 'dark' || theme === 'light';
  const colored = scheme !== null && scheme !== 'magenta' && Object.hasOwn(bars, scheme);
  if (chosen) dataset.theme = theme;
  if (colored) dataset.scheme = scheme;
  if (chosen || colored) {
    for (const bar of document.querySelectorAll('meta[name=theme-color]')) {
      const dark = chosen ? theme === 'dark' : bar.matches('[media*=dark]');
      bar.content = dark ? bars[colored ? scheme : 'magenta'] : '#ffffff';
    }
  }
} catch {
  // Storage is blocked. The page follows the OS.
}
