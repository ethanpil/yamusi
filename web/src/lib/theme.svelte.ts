export type ThemeChoice = 'system' | 'dark' | 'light';

/** public/theme.js reads the same key before the first paint. */
const key = 'yamusi-theme';

/** The color of the bar above the app, as in index.html and public/theme.js. It is --panel in app.css. */
const bars = { dark: '#251a22', light: '#ffffff' };

/** The theme for this browser. "system" follows the OS. The colors are in app.css. */
class Theme {
  choice = $state<ThemeChoice>(read());

  set(choice: ThemeChoice): void {
    this.choice = choice;
    const root = document.documentElement;
    if (choice === 'system') delete root.dataset.theme;
    else root.dataset.theme = choice;
    for (const bar of document.querySelectorAll<HTMLMetaElement>('meta[name=theme-color]')) {
      bar.content = bars[choice === 'system' ? (bar.media.includes('dark') ? 'dark' : 'light') : choice];
    }
    try {
      if (choice === 'system') localStorage.removeItem(key);
      else localStorage.setItem(key, choice);
    } catch {
      // Storage is blocked. The choice lasts until the page closes.
    }
  }
}

function read(): ThemeChoice {
  const choice = document.documentElement.dataset.theme;
  return choice === 'dark' || choice === 'light' ? choice : 'system';
}

export const theme = new Theme();
