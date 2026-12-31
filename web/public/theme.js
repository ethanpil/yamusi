// Applies the saved theme before the first paint, so the page doesn't flash. The app's
// src/lib/theme.svelte.ts writes this key. A separate file, because the
// Content-Security-Policy forbids inline scripts.
try {
  const theme = localStorage.getItem('yamusi-theme');
  if (theme === 'dark' || theme === 'light') {
    document.documentElement.dataset.theme = theme;
    // The bar above the app has the color of the page, see --panel in app.css.
    for (const bar of document.querySelectorAll('meta[name=theme-color]')) {
      bar.content = theme === 'dark' ? '#251a22' : '#ffffff';
    }
  }
} catch {
  // Storage is blocked. The page follows the OS.
}
