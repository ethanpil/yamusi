export type ThemeChoice = 'system' | 'dark' | 'light';

/**
 * The color schemes, and what people call them. The bar is the color above the app in the dark theme, as in
 * public/theme.js. It is --panel in app.css and schemes.css. In the light theme, it is always white.
 */
const known = {
  magenta: { label: 'Magenta', bar: '#251a22' },
  purple: { label: 'Purple', bar: '#211b28' },
  blue: { label: 'Blue', bar: '#161e2b' },
  teal: { label: 'Teal', bar: '#0f2223' },
  green: { label: 'Green', bar: '#162118' },
  yellow: { label: 'Yellow', bar: '#251d05' },
  orange: { label: 'Orange', bar: '#291a0d' },
  gray: { label: 'Gray', bar: '#171717' },
};

export type Scheme = keyof typeof known;

export const schemes = Object.entries(known).map(([value, { label }]) => ({ value: value as Scheme, label }));

/** public/theme.js reads the same keys before the first paint. */
const themeKey = 'yamusi-theme';
const schemeKey = 'yamusi-scheme';

/** The theme and color scheme for this browser. "system" follows the OS. The colors are in app.css and schemes.css. */
class Theme {
  choice = $state<ThemeChoice>(readChoice());
  scheme = $state<Scheme>(readScheme());

  set(choice: ThemeChoice): void {
    this.choice = choice;
    const root = document.documentElement;
    if (choice === 'system') delete root.dataset.theme;
    else root.dataset.theme = choice;
    this.#colorBars();
    save(themeKey, choice === 'system' ? null : choice);
  }

  setScheme(scheme: Scheme): void {
    this.scheme = scheme;
    const root = document.documentElement;
    if (scheme === 'magenta') delete root.dataset.scheme;
    else root.dataset.scheme = scheme;
    this.#colorBars();
    save(schemeKey, scheme === 'magenta' ? null : scheme);
  }

  #colorBars(): void {
    for (const bar of document.querySelectorAll<HTMLMetaElement>('meta[name=theme-color]')) {
      const dark = this.choice === 'system' ? bar.matches('[media*=dark]') : this.choice === 'dark';
      bar.content = dark ? known[this.scheme].bar : '#ffffff';
    }
  }
}

/** Saves a choice, or forgets it if it is the usual one. */
function save(key: string, value: string | null): void {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, value);
  } catch {
    // Storage is blocked. The choice lasts until the page closes.
  }
}

function readChoice(): ThemeChoice {
  const choice = document.documentElement.dataset.theme;
  return choice === 'dark' || choice === 'light' ? choice : 'system';
}

function readScheme(): Scheme {
  const scheme = document.documentElement.dataset.scheme;
  return schemes.find(({ value }) => value === scheme)?.value ?? 'magenta';
}

export const theme = new Theme();
