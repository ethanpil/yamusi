const names = new Intl.DisplayNames(['en'], { type: 'region', fallback: 'none' });

/** The short name of a country, such as "Brazil" for BR. Empty for codes that don't exist. */
export function countryName(code: string | undefined): string {
  try {
    return (code && names.of(code)) || '';
  } catch {
    return ''; // Anyone can add stations to Radio Browser, also with made-up countries.
  }
}
