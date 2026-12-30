// Paths on the server, which can run on Windows, too.

const separators = /[\\/]+/;

/** The last part, such as "Music" for /srv/Music. Empty for the top. */
export function nameOf(path: string): string {
  return path.split(separators).filter(Boolean).at(-1) ?? '';
}

/** The directory that holds this one. Empty for the top, where the server starts by itself. */
export function parentOf(path: string): string {
  const end = path.replace(/[\\/]+$/, '');
  const at = Math.max(end.lastIndexOf('/'), end.lastIndexOf('\\'));
  if (at <= 0) return '';
  const parent = end.slice(0, at);
  return /^[a-z]:$/i.test(parent) ? `${parent}\\` : parent;
}
