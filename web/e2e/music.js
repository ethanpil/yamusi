// Creates a tiny music folder: silent WAV files that take almost no space on the disk.
import { mkdirSync, openSync, writeSync, ftruncateSync, closeSync } from 'node:fs';
import { join } from 'node:path';

const seconds = 120; // Longer than any test needs, so that no song ends in the middle of one.
const bytesPerSecond = 44100 * 2; // Mono, 16 bit

/** The album that the tests play. */
export const album = { artist: 'Paper Harbor', title: 'Quiet Signals' };
export const songs = ['First Light', 'Second Tide', 'Third Window', 'Fourth Lantern', 'Fifth Orchard'];
/** Another one, with names that are hard to lay out. */
export const other = {
  artist: '真夜中の灯台',
  title: 'The Exceptionally Long Title of an Album That Never Fits Anywhere, Volume Two',
};
/** Its folder has separate accents, as a Mac writes them, and its tags don't. */
export const italian = {
  artist: 'Caffè Lunare',
  title: "Città d'acqua",
  songs: ['Perché no', 'Così è già lunedì'],
};
/** The second song has vowel points, and the third one brackets and an abbreviation. */
export const hebrew = {
  artist: 'נועה ברקת',
  title: 'מכתב מהים',
  songs: ['גלים', 'שָׁלוֹם יָם', 'תחנת צה״ל 7 (הופעה חיה)'],
};

export function createMusic(directory) {
  for (const { artist, title } of [album, other]) {
    const folder = join(directory, artist, title);
    mkdirSync(folder, { recursive: true });
    songs.forEach((song, i) => {
      const name = title === album.title ? song : `${song} 海の手紙`;
      const tags = { INAM: name, IART: artist, IPRD: title, ITRK: `${i + 1}`, IGNR: 'Test', ICRD: '2024' };
      writeSong(join(folder, `${i + 1}.wav`), tags);
    });
  }
  for (const { artist, title, songs } of [italian, hebrew]) {
    const folder = join(directory, artist.normalize('NFD'), title.normalize('NFD'));
    mkdirSync(folder, { recursive: true });
    songs.forEach((name, i) => {
      const tags = { INAM: name, IART: artist, IPRD: title, ITRK: `${i + 1}`, IGNR: 'Test', ICRD: '2024' };
      writeSong(join(folder, `${i + 1} ${name.normalize('NFD')}.wav`), tags);
    });
  }
}

export function writeSong(path, tags) {
  const format = Buffer.alloc(16);
  format.writeUInt16LE(1, 0); // PCM
  format.writeUInt16LE(1, 2); // Channels
  format.writeUInt32LE(44100, 4);
  format.writeUInt32LE(bytesPerSecond, 8);
  format.writeUInt16LE(2, 12);
  format.writeUInt16LE(16, 14);

  const info = Object.entries(tags).map(([id, text]) => chunk(id, Buffer.from(`${text}\0`)));
  const sound = seconds * bytesPerSecond;
  const head = Buffer.concat([
    Buffer.from('WAVE'),
    chunk('fmt ', format),
    chunk('LIST', Buffer.concat([Buffer.from('INFO'), ...info])),
    header('data', sound),
  ]);
  const start = Buffer.concat([header('RIFF', head.length + sound), head]);

  const file = openSync(path, 'w');
  writeSync(file, start);
  ftruncateSync(file, start.length + sound); // Silence is zeros, which file systems don't store.
  closeSync(file);
}

function chunk(id, body) {
  return Buffer.concat([header(id, body.length), body, Buffer.alloc(body.length % 2)]);
}

function header(id, size) {
  const bytes = Buffer.alloc(8);
  bytes.write(id, 'latin1');
  bytes.writeUInt32LE(size, 4);
  return bytes;
}
