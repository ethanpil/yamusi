// Applies the saved theme before the first paint, so the page doesn't flash. The app's
// src/lib/theme.svelte.ts writes this key. A separate file, because the
// Content-Security-Policy forbids inline scripts.
try {
  const theme = localStorage.getItem('yamusi-theme');
  if (theme === 'dark' || theme === 'light') document.documentElement.dataset.theme = theme;
} catch {
  // Storage is blocked. The page follows the OS.
}
