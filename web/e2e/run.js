// Uses the real app in a real browser, against simulated receivers. Run it with "make e2e".
//
// Playwright isn't a dependency, because it downloads browsers. This uses one that is installed on
// the computer, and does nothing without it. Each step goes on where the one before it ended.
import assert from 'node:assert/strict';
import { mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { album, hebrew, italian, other, songs } from './music.js';
import { password, startYamusi, until } from './server.js';
import { startStation } from './station.js';

let chromium;
try {
  ({ chromium } = createRequire(import.meta.url)('playwright'));
} catch {
  console.log('Skipped: Playwright is not installed. To run this test: npm install --global playwright');
  console.log('Then run "npx playwright install chromium", and set NODE_PATH to "$(npm root --global)".');
  process.exit(0);
}

const yamusi = await startYamusi();
let station, browser, context, page;
const errors = [];

async function start() {
  station = await startStation();
  // Without a UTF-8 locale, Chromium on Linux can't name downloads in other scripts.
  const env = { ...process.env, LC_ALL: 'C.UTF-8' };
  // A microphone that beeps, and no question for permission.
  const args = ['--use-fake-device-for-media-stream', '--use-fake-ui-for-media-stream'];
  browser = await chromium.launch({ env, args });
  context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  context.setDefaultTimeout(15_000);
  page = await open(context);
}

async function open(from) {
  const opened = await from.newPage();
  opened.on('pageerror', (error) => errors.push(error.message));
  opened.on('console', (message) => {
    // The browser logs every 401, 404, and 409, which are part of normal use here.
    if (message.type() === 'error' && !/status of 4\d\d/.test(message.text())) {
      errors.push(message.text());
    }
  });
  return opened;
}

const button = (name, options = {}) =>
  page.getByRole('button', { name, exact: typeof name === 'string', ...options });
/** A zone, group, or receiver in the list. Its name starts the button's text. */
const entry = (name) => page.getByRole('button', { name: new RegExp(`^${name}`) }).first();
const dialog = (name) => page.getByRole('dialog', { name });
const pressed = (name) => entry(name).getAttribute('aria-pressed');

async function request(method, path, data) {
  const answer = await context.request.fetch(`${yamusi.url}/api/v1${path}`, { method, data });
  assert(answer.ok(), `${method} ${path}: ${answer.status()} ${await answer.text()}`);
  return answer.status() === 204 ? null : answer.json();
}

const state = () => request('GET', '/state');

async function zone(name) {
  const { receivers } = await state();
  return receivers.flatMap((receiver) => receiver.zones).find((found) => found.name === name);
}

/** What plays in a zone, or null. */
async function hears(name) {
  const { streams } = await state();
  const { id } = await zone(name);
  const stream = streams.find((found) => found.zoneIds.includes(id));
  return stream && ['playing', 'loading'].includes(stream.state) ? stream : null;
}

async function queue() {
  const stream = await hears('Kitchen');
  const { items } = await request('GET', `/streams/${stream.id}/queue`);
  return items.map((item) => item.track.title);
}

/** Scrolls with a finger that comes down on a slider, which must not change it. */
async function scrollFromSlider(context, name) {
  const slider = page.getByRole('slider', { name, exact: true });
  await page.waitForTimeout(400); // It ignores taps right after it appears.
  const before = await slider.inputValue();
  const box = await slider.boundingBox();
  const [x, y] = [box.x + box.width * 0.9, box.y + box.height / 2];
  const session = await context.newCDPSession(page);
  const touch = (type, touchPoints) => session.send('Input.dispatchTouchEvent', { type, touchPoints });
  await touch('touchStart', [{ x, y }]);
  for (let i = 1; i <= 10; i++) await touch('touchMove', [{ x, y: y - i * 12 }]);
  await touch('touchEnd', []);
  await page.waitForTimeout(300);
  assert.equal(await slider.inputValue(), before, 'scrolling changed the volume');
  assert.equal(`${(await zone('Kitchen')).volume}`, before);
}

const steps = {
  'signs in': async () => {
    await page.goto(yamusi.url);
    await page.getByLabel('Password').fill('wrong password');
    await button('Sign in').click();
    await page.getByText('Wrong password').waitFor();
    await page.getByLabel('Password').fill(password);
    await button('Sign in').click();
    await page.getByRole('heading', { name: 'Home' }).waitFor();
    assert.equal(await page.title(), 'Home · Yamusi');
  },

  'renames a zone in settings': async () => {
    await page.getByRole('link', { name: 'Settings' }).click();
    await page.getByRole('link', { name: /Receivers and zones/ }).click();
    await page.getByRole('link', { name: /RX-A6A/ }).click();
    const names = page.locator('main').getByLabel('Name', { exact: true });
    for (const [i, name] of ['Living room', 'Kitchen', 'Patio'].entries()) {
      await names.nth(i).fill(name);
      await names.nth(i).press('Enter');
      await entry(name).waitFor();
    }
    // The second receiver has a zone with the default name, too.
    const { receivers } = await state();
    const ids = receivers.find(({ name }) => name === 'RX-S602').zones.map(({ id }) => id);
    await request('PATCH', `/zones/${ids[0]}`, { name: 'Den' });
    await request('PATCH', `/zones/${ids[1]}`, { name: 'Office' });
    await entry('Office').waitFor();
  },

  'changes the scan schedule': async () => {
    await page.getByRole('link', { name: 'Settings' }).first().click();
    await page.getByRole('link', { name: /Music folders/ }).click();
    await page.getByLabel('Scheduled scan').selectOption('Every week');
    await until(async () => (await request('GET', '/settings')).scanEvery === 'weekly', 'the setting');
  },

  "lists songs that can't be read": async () => {
    const folder = join(yamusi.music, 'Rainy Attic');
    await mkdir(folder);
    await writeFile(join(folder, 'Noise.mp3'), 'not music');
    await button('Scan now').click();
    await page.getByRole('link', { name: "1 song can't be read" }).click();
    await page.getByRole('heading', { name: 'Unreadable songs' }).waitFor();
    const list = page.getByRole('list', { name: 'Unreadable songs' });
    await list.getByText('Noise.mp3').waitFor();
    await list.getByText(/Rainy Attic/).waitFor();
    await list.getByText(/Damaged or not audio/).waitFor();
    const [{ triedAt }] = (await request('GET', '/library/unreadable')).items;
    await button('Try again').click();
    const again = async () => (await request('GET', '/library/unreadable')).items[0].triedAt > triedAt;
    await until(again, 'another try');
    await button('Try again').waitFor(); // The scan is over.
    await rm(folder, { recursive: true });
    await page.getByText('No unreadable songs').waitFor(); // The list follows the disk.
  },

  'selects one zone, several, and none': async () => {
    await entry('Kitchen').click();
    assert.equal(await pressed('Kitchen'), 'true');
    await entry('Den').click();
    assert.equal(await pressed('Kitchen'), 'false', 'a tap selects only that zone');
    await button('Add Kitchen').click();
    assert.equal(await pressed('Kitchen'), 'true');
    assert.equal(await pressed('Den'), 'true');
    await button('Clear').click();
    await page.getByText('No zone selected').waitFor();
  },

  'saves and selects a group': async () => {
    await entry('Living room').click();
    await button('Add Kitchen').click();
    await button('Save as group').click();
    await dialog('New group').getByLabel('Name').fill('Cooking');
    await button('Save group').click();
    await entry('Den').click();
    await entry('Cooking').click();
    assert.equal(await pressed('Cooking'), 'true');
    assert.equal(await pressed('Living room'), 'true');
    assert.equal(await pressed('RX-A6A'), 'mixed');
  },

  'selects a whole receiver': async () => {
    await entry('RX-A6A').click();
    await page.getByText('All of RX-A6A').waitFor();
    assert.equal(await pressed('Patio'), 'true');
    assert.equal(await pressed('Den'), 'false');
  },

  'ignores the second tap of a double tap on a row that moved': async () => {
    await page.setViewportSize({ width: 1440, height: 1600 }); // Nothing scrolls, so the row must move.
    const { receivers } = await state();
    const [first, last] = [receivers[0], receivers.at(-1)];
    await button('Clear').click();
    await entry(`${first.name}, all zones`).click();
    const row = page.locator('aside').getByRole('button', { name: new RegExp(`^${last.zones.at(-1).name}`) });
    await page.waitForTimeout(300); // For the new size.
    const { x, y } = await row.boundingBox();
    const volumes = async () => (await state()).receivers.flatMap(({ zones }) => zones.map((z) => z.volume));
    const before = await volumes();
    await page.mouse.click(x + 60, y + 20);
    await page.waitForTimeout(100);
    assert((await row.boundingBox()).y < y, 'the row moves up');
    await page.mouse.click(x + 60, y + 20);
    assert.equal(await row.getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('aside .zone.on').count(), 1);
    assert.deepEqual(await volumes(), before);
    await page.setViewportSize({ width: 1440, height: 900 });
  },

  'asks before it selects everything': async () => {
    const question = dialog('Play to every zone on all devices?');
    await entry('Everywhere').click();
    await question.getByRole('button', { name: 'Cancel' }).click();
    assert.equal(await pressed('Den'), 'false');
    await entry('Everywhere').click();
    await question.getByRole('button', { name: 'Yes, everywhere' }).click();
    await question.waitFor({ state: 'detached' });
    assert.equal(await pressed('Den'), 'true');
    assert.equal(await pressed('Office'), 'true');
  },

  'asks where to play when nothing is selected': async () => {
    await button('Clear').click();
    await page.getByRole('link', { name: 'Library' }).click();
    await button(`Play ${album.title}`).click();
    const where = dialog(`Where should ${album.title} play?`);
    await where.getByRole('button', { name: /^Cooking/ }).click();
    await where.getByRole('button', { name: 'Play in Cooking' }).click();
    await page.getByText(`${album.title} is playing in Cooking`).waitFor();
    assert.equal((await hears('Kitchen')).now.title, songs[0]);
    assert.equal((await hears('Kitchen')).id, (await hears('Living room')).id);
    assert.equal(await pressed('Cooking'), 'true');
  },

  'sets the volume and keeps the balance': async () => {
    const ids = [(await zone('Living room')).id, (await zone('Kitchen')).id];
    await request('PUT', '/zones/volume', { zoneIds: [ids[0]], volume: 60 });
    await request('PUT', '/zones/volume', { zoneIds: [ids[1]], volume: 30 });
    const slider = page.getByRole('slider', { name: 'Volume of Cooking' });
    await until(async () => (await slider.inputValue()) === '60', 'the volume');
    const box = await slider.boundingBox();
    await page.mouse.move(box.x + box.width * 0.6, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width * 0.4, box.y + box.height / 2, { steps: 10 });
    await page.mouse.up();
    await until(async () => {
      const [loud, quiet] = [(await zone('Living room')).volume, (await zone('Kitchen')).volume];
      return Math.abs(loud - 40) < 5 && Math.abs(loud - 2 * quiet) <= 3;
    }, 'both volumes');
  },

  'reorders the queue': async () => {
    await button('Queue').click();
    await page.getByRole('heading', { name: 'Queue', level: 1 }).waitFor();
    await button('Queue', { pressed: true }).click();
    await page.getByRole('heading', { name: 'Library', level: 1 }).waitFor();
    await button('Queue', { pressed: false }).press('Enter');
    const grip = button(`Move ${songs[4]}`);
    const [from, to] = [await grip.boundingBox(), await button(`Move ${songs[1]}`).boundingBox()];
    await page.mouse.move(from.x + 10, from.y + 20);
    await page.mouse.down();
    // Other news from the house must not end the drag.
    await request('PUT', '/zones/volume', { zoneIds: [(await zone('Kitchen')).id], volume: 25 });
    const slider = page.getByRole('slider', { name: 'Volume of Kitchen' });
    await until(async () => (await slider.inputValue()) === '25', 'the volume');
    await page.mouse.move(to.x + 10, to.y + 10, { steps: 12 });
    await page.mouse.up();
    const dragged = [songs[0], songs[4], songs[1], songs[2], songs[3]];
    await until(async () => `${await queue()}` === `${dragged}`, 'the dragged song');
    await grip.focus();
    await page.keyboard.press('ArrowDown');
    const pushed = [songs[0], songs[1], songs[4], songs[2], songs[3]];
    await until(async () => `${await queue()}` === `${pushed}`, 'the moved song');
  },

  'plays and queues from the menu of a card': async () => {
    await page.getByRole('link', { name: 'Library' }).click();
    const choose = async (label) => {
      await button(`More for ${other.title}`).click();
      await page.getByRole('menuitem', { name: label }).click();
    };
    const before = await queue();
    const added = (await request('GET', '/library/albums')).items.find(({ title }) => title === other.title).trackCount;
    await choose('Play next');
    await until(async () => (await queue()).length === before.length + added, 'the album after this song');
    const between = await queue();
    assert.equal(between[0], before[0]);
    assert.deepEqual(between.slice(1 + added), before.slice(1));
    await choose('Add to queue');
    await until(async () => (await queue()).length === before.length + 2 * added, 'the album at the end');
    assert.deepEqual((await queue()).slice(0, between.length), between);
    assert.equal((await hears('Kitchen')).now.title, before[0]);
  },

  'undoes changes of the queue': async () => {
    const before = await queue();
    await button('Queue').click();
    await page.getByText(/ songs\W+\d+ min left/).waitFor();
    await button(`More for ${songs[1]}`).click();
    await page.getByRole('menuitem', { name: 'Remove from queue' }).click();
    await page.getByText('Removed from queue').waitFor();
    assert.equal((await queue()).length, before.length - 1);
    await button('Undo').click();
    await until(async () => `${await queue()}` === `${before}`, 'the song');
    await button('Clear queue').click();
    await dialog('Clear the queue?').getByRole('button', { name: 'Clear queue' }).click();
    await page.getByText('Queue cleared').waitFor();
    assert.equal((await queue()).length, 1);
    await button('Undo').click();
    await until(async () => `${await queue()}` === `${before}`, 'the whole queue');
    const stream = await hears('Kitchen');
    assert.equal(stream.now.title, before[0]);
    const { items } = await request('GET', `/streams/${stream.id}/queue`);
    // The next steps need the queue without the album that the last one added twice.
    const added = (before.length - songs.length) / 2;
    const entryIds = [...items.slice(1, 1 + added), ...items.slice(-added)].map(({ id }) => id);
    await request('POST', `/streams/${stream.id}/queue/remove`, { zoneIds: stream.zoneIds, entryIds });
  },

  'makes a playlist and puts it in order': async () => {
    await page.getByRole('link', { name: 'Library' }).click();
    await page.getByRole('link', { name: album.title }).click();
    await button(`More for ${album.title}`).click();
    await page.getByRole('menuitem', { name: 'Add to playlist' }).click();
    await dialog('New playlist').getByLabel('Name').fill('Evening');
    await page.keyboard.press('Enter');
    await page.getByText('Added to Evening').waitFor();
    await button(`More for ${songs[1]}`).click();
    await page.getByRole('menuitem', { name: 'Add to playlist' }).click();
    await page.waitForTimeout(400); // Dialogs ignore taps right after they open.
    await dialog('Add to playlist').getByRole('button', { name: /^Evening/ }).dblclick();
    await button('Add again').click();
    await dialog('Add to playlist').waitFor({ state: 'detached' });

    // Of an album, people can add only what is new.
    const evening = (await request('GET', '/playlists')).items.find(({ name }) => name === 'Evening');
    const { items: kept } = await request('GET', `/playlists/${evening.id}/tracks`);
    await request('POST', `/playlists/${evening.id}/remove`, { entryIds: [kept[4].id] });
    await button(`More for ${album.title}`).click();
    await page.getByRole('menuitem', { name: 'Add to playlist' }).click();
    await page.waitForTimeout(400);
    await dialog('Add to playlist').getByRole('button', { name: /^Evening/ }).click();
    const repeated = dialog('4 of 5 songs are already in Evening');
    // Enter must not answer a question that nobody has read yet.
    await repeated.waitFor();
    await page.keyboard.press('Enter');
    await repeated.getByRole('button', { name: 'Add new songs' }).click();
    await page.getByText('1 song added to Evening').waitFor();
    await dialog('Add to playlist').waitFor({ state: 'detached' });
    const { items: grown } = await request('GET', `/playlists/${evening.id}/tracks`);
    assert.deepEqual(grown.map((entry) => entry.track.title), [...songs.slice(0, 4), songs[1], songs[4]]);
    // The next steps need the songs in another order.
    await request('POST', `/playlists/${evening.id}/move`, { entryIds: [grown[4].id] });

    await page.getByRole('link', { name: 'Playlists' }).click();
    await page.getByRole('link', { name: 'Evening' }).click();
    const { items: all } = await request('GET', '/playlists');
    const path = `/playlists/${all.find(({ name }) => name === 'Evening').id}`;
    const entries = async () => (await request('GET', `${path}/tracks`)).items;
    const holds = (...at) =>
      until(async () => {
        const titles = (await entries()).map((entry) => entry.track.title);
        return `${titles}` === `${at.map((i) => songs[i])}`;
      }, `the songs ${at}`);
    await holds(0, 1, 2, 3, 4, 1);
    await button(`Move ${songs[3]}`).focus();
    await page.keyboard.press('ArrowUp');
    await holds(0, 1, 3, 2, 4, 1);

    // The menu stays with its song when somebody else's change puts another one in the row.
    await button(`More for ${songs[3]}`).click();
    await request('POST', `${path}/remove`, { entryIds: [(await entries())[0].id] });
    await page.locator('[data-row="1"]').getByText(songs[3]).waitFor();
    await page.locator('[data-row="2"]').getByText(songs[2]).waitFor();
    await page.getByRole('menuitem', { name: 'Remove from playlist' }).click();
    await holds(1, 2, 4, 1);

    // The second copy of a song goes on from its own place.
    await page.locator('[data-row="3"]').getByText(songs[1]).waitFor();
    await page.locator('[data-row="3"] .main').click();
    await until(async () => (await hears('Kitchen'))?.queue.index === 3, 'the last song');
    await button('Undo').click();
    // Undo makes a new stream, so the old one can be gone between two requests.
    const undone = async () => (await hears('Kitchen'))?.now.album === album.title && (await queue()).length === 5;
    await until(() => undone().catch(() => false), 'the album');
  },

  'imports, exports, and deletes a playlist': async () => {
    const choose = (name, ...lines) =>
      page.locator('input[type=file]').setInputFiles({
        name,
        mimeType: 'audio/x-mpegurl',
        buffer: Buffer.from(lines.join('\n')),
      });
    const path = `${album.artist}/${album.title}/1.wav`;
    await page.getByRole('link', { name: 'Playlists' }).first().click();
    await page.getByRole('heading', { name: 'Playlists', level: 1 }).waitFor();
    await choose('夜の海.m3u8', '#EXTM3U', path, 'Nobody/Gone.mp3', 'http://radio.example/live');
    const report = dialog('1 song imported');
    await report.getByRole('list', { name: 'Not found' }).getByText('Nobody/Gone.mp3').waitFor();
    await report.getByRole('list', { name: 'Stations left out' }).getByText('radio.example').waitFor();
    await button('Open playlist').click();
    await page.getByRole('heading', { name: '夜の海' }).waitFor();

    // The page follows what somebody else does to the playlist.
    const id = page.url().split('/').at(-1);
    await request('PATCH', `/playlists/${id}`, { name: 'Night sea' });
    const more = button('More for Night sea');
    await more.click();
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      page.getByRole('menuitem', { name: 'Export' }).click(),
    ]);
    assert.equal(download.suggestedFilename(), 'Night sea.m3u8');
    await more.click();
    await page.getByRole('menuitem', { name: 'Delete playlist' }).click();
    await button('Delete playlist').click();
    await page.getByText('Night sea deleted').waitFor();
    assert.equal(new URL(page.url()).pathname, '/playlists');
  },

  'finds, plays, and collects songs with Hebrew and Italian names': async () => {
    const [, peace, station7] = hebrew.songs;
    const find = async (text) => {
      const field = page.getByRole('textbox', { name: 'Search' });
      await field.fill(text);
      return field;
    };
    /** Where a text is on the screen. */
    const places = (element) => element.evaluate((node) => {
      const range = document.createRange();
      range.selectNodeContents(node);
      const { left, right } = range.getBoundingClientRect();
      return { left, right, direction: getComputedStyle(node).direction };
    });

    await find('perche no');
    await button(new RegExp(`^${italian.songs[0]}`)).waitFor();
    await find('שלום ים'); // Without the vowel points
    await button(new RegExp(`^${peace}`)).waitFor();
    const field = await find('צה"ל 7');
    const row = button(new RegExp(`^${station7.slice(0, 10)}`));
    await row.waitFor();
    assert.equal(await field.evaluate((node) => getComputedStyle(node).direction), 'rtl');
    await page.reload();
    assert.equal(await field.inputValue(), 'צה"ל 7');
    const title = await places(row.getByText(station7));
    const artist = await places(row.getByText(hebrew.artist));
    const from = await places(row.getByText(hebrew.title));
    assert.equal(title.direction, 'rtl');
    assert(Math.abs(title.left - artist.left) < 2, 'the lines start at the same side');
    assert(artist.right < from.left, 'the artist comes before the album');

    assert.equal(await pressed('Cooking'), 'true', 'a reload keeps the zones');
    await row.click();
    await until(async () => (await hears('Kitchen'))?.now.title === station7, 'the Hebrew song');
    await page.getByText('is playing in Cooking').waitFor();

    await button(`More for \u2068${station7}\u2069`).click();
    await page.getByRole('menuitem', { name: 'Add to playlist' }).click();
    const picker = dialog('Add to playlist').getByRole('button', { name: 'New playlist' });
    const naming = dialog('New playlist').getByLabel('Name'); // Comes at once if there is no playlist yet.
    await picker.or(naming).waitFor();
    await page.waitForTimeout(400); // Dialogs ignore taps right after they open.
    if (await picker.isVisible()) await picker.click();
    const name = 'הרשימה שלי: è così';
    await naming.fill(name);
    await page.keyboard.press('Enter');
    await until(async () => (await request('GET', '/playlists')).items.some((p) => p.name === name), 'the playlist');
    const { items } = await request('GET', '/playlists');
    const { id } = items.find((playlist) => playlist.name === name);
    await request('POST', `/playlists/${id}/tracks`, {
      items: (await request('GET', '/search?q=perche')).tracks.map((t) => ({ kind: 'track', id: t.id })),
    });
    await page.getByRole('link', { name: 'Playlists' }).first().click();
    await page.getByRole('link', { name }).click();
    await page.getByRole('heading', { name }).waitFor();
    await button(`More for \u2068${name}\u2069`).click();
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      page.getByRole('menuitem', { name: 'Export' }).click(),
    ]);
    assert.equal(download.suggestedFilename(), 'הרשימה שלי_ è così.m3u8');
    await page.getByRole('link', { name: 'Playlists' }).first().click();
    await page.locator('input[type=file]').setInputFiles({
      name: 'עותק.m3u8',
      mimeType: 'audio/x-mpegurl',
      buffer: await readFile(await download.path()),
    });
    await page.waitForURL(/\/playlists\/\d+$/);
    await page.getByRole('heading', { name }).waitFor(); // The file holds the name, too.
    const copy = { id: page.url().split('/').at(-1) };
    assert.notEqual(copy.id, id);
    const copied = (await request('GET', `/playlists/${copy.id}/tracks`)).items.map((e) => e.track.title);
    assert.deepEqual(copied, [station7, italian.songs[0]]);

    // Back to the album for the next steps.
    const { items: albums } = await request('GET', '/library/albums');
    const { id: first } = albums.find((found) => found.title === album.title);
    const zoneIds = [(await zone('Living room')).id, (await zone('Kitchen')).id];
    await request('POST', '/play', { item: { kind: 'album', id: first }, zoneIds });
    await until(async () => (await hears('Kitchen'))?.now.album === album.title, 'the album');
  },

  'searches from the page that is open, and online only when asked': async () => {
    const field = page.getByRole('textbox', { name: 'Search' });
    const where = page.getByRole('button', { name: /^Search in/ });
    const online = [];
    // Never the real Radio Browser, which volunteers run.
    await page.route(/\/api\/v1\/stations\/(search|countries|tags)/, (route) => {
      online.push(route.request().url());
      const station = { id: 'rb-1', name: 'Lighthouse FM', url: 'http://radio.example/', tags: [], countryCode: 'IT' };
      const items = route.request().url().includes('/search') ? [station] : [];
      return route.fulfill({ json: { items, more: false } });
    });

    await page.getByRole('link', { name: 'Playlists' }).first().click();
    await page.getByRole('heading', { name: 'Playlists', level: 1 }).waitFor();
    await page.keyboard.press('/');
    await page.keyboard.type(album.title, { delay: 20 });
    await page.getByText('No matches in Playlists.').waitFor();
    await page.getByRole('link', { name: album.title, exact: true }).waitFor();
    assert.equal(await page.locator('nav [aria-current]').count(), 0);
    assert.equal(await field.evaluate((node) => node === document.activeElement), true);
    await page.keyboard.press('Escape');
    await page.getByRole('heading', { name: 'Playlists', level: 1 }).waitFor();

    // Genres and folders come below the rest.
    await field.fill('test');
    await page.getByRole('list', { name: 'Genres' }).getByRole('link', { name: /^Test/ }).waitFor();
    await field.fill(hebrew.title.slice(0, 4)); // The folder has it in another spelling.
    const folders = page.getByRole('list', { name: 'Folders' });
    await folders.getByRole('link', { name: new RegExp(`^${hebrew.title}`) }).click();
    await page.getByRole('heading', { name: hebrew.title, level: 1 }).waitFor();
    assert.match(page.url(), /\/folders\/\d+$/);
    await page.getByRole('link', { name: 'Playlists' }).first().click();
    await page.getByRole('heading', { name: 'Playlists', level: 1 }).waitFor();

    await field.fill('evening');
    await page.getByRole('link', { name: 'Evening' }).waitFor();
    await where.click();
    await page.getByRole('menuitemradio', { name: 'Inputs' }).click();
    await field.fill('hdmi 1');
    const inputs = page.getByRole('list', { name: 'Inputs' });
    await inputs.getByRole('button', { name: /RX-A6A/ }).waitFor();
    await inputs.getByRole('button', { name: /RX-S602/ }).waitFor();
    await page.reload();
    await inputs.getByRole('button', { name: /RX-A6A/ }).waitFor();
    assert.equal(await field.inputValue(), 'hdmi 1');
    assert.equal(await where.textContent(), 'Inputs');
    // The browser gets the address later than the page, but not too late for a reload.
    await field.press('End');
    await page.keyboard.type('234', { delay: 5 });
    await page.reload();
    assert.equal(await field.inputValue(), 'hdmi 1234');

    await page.getByRole('link', { name: 'Radio' }).click();
    await field.fill('lighthouse');
    await button('Find stations online').waitFor();
    assert.deepEqual(online, []);
    await button('Find stations online').click();
    await page.getByText('Lighthouse FM').waitFor();
    assert.equal(await where.textContent(), 'Online stations');
    assert.equal(await field.inputValue(), 'lighthouse');
    const asked = online.length;
    await where.click();
    await page.getByRole('menuitemradio', { name: 'Library' }).click();
    await page.getByTitle('Clear', { exact: true }).click(); // Not the one for the zones.
    await page.getByRole('heading', { name: 'Radio', level: 1 }).waitFor();
    assert.equal(await where.textContent(), 'Library');
    await field.fill('evening');
    await page.getByRole('link', { name: 'Evening' }).waitFor();
    assert(online.slice(asked).every((url) => !url.includes('evening')));
    await page.keyboard.press('Escape');
    await page.getByRole('link', { name: 'My stations' }).click();
    await page.getByRole('heading', { name: 'Radio', level: 1 }).waitFor();
    const before = online.length;
    assert.equal(await where.textContent(), 'Radio');
    await field.fill('light');
    await page.getByText('No matches').waitFor();
    assert.equal(online.length, before);
    await page.unroute(/\/api\/v1\/stations\/(search|countries|tags)/);
  },

  'asks before it changes other zones': async () => {
    await entry('Patio').click();
    await page.getByRole('link', { name: 'Library' }).click();
    await button(`Play ${other.title}`).click();
    await button('Stop those zones').waitFor();
    await button('Cancel').click();
    assert.equal((await hears('Kitchen')).now.album, album.title);
    assert.equal(await hears('Patio'), null);
    await button(`Play ${other.title}`).click();
    await button('Stop those zones').click();
    await until(async () => (await hears('Patio'))?.now.album === other.title, 'the other album');
    assert.equal(await hears('Kitchen'), null);
  },

  'undoes it': async () => {
    await button('Undo').click();
    await until(async () => (await hears('Kitchen'))?.now.album === album.title, 'the first album');
    assert.equal(await hears('Patio'), null);
  },

  'turns off a zone after the song': async () => {
    await entry('Den').click();
    await button(`Play ${album.title}`).click();
    await until(async () => (await hears('Den'))?.state === 'playing', 'the music');
    await button(/open player/).click();
    const tool = (name) => dialog('Player').getByRole('button', { name, exact: true });
    const timer = dialog('Sleep timer');
    await tool('Sleep timer').click();
    const finish = timer.getByRole('switch', { name: 'Finish the song' });
    assert.equal(await finish.isChecked(), false);
    await finish.click();
    await timer.getByRole('button', { name: '15 min' }).click();
    await tool('Off in 15 min').click();
    assert.equal(await finish.isChecked(), true);
    assert.equal((await zone('Den')).sleepAfterSong, true);
    await finish.click();
    await page.waitForTimeout(400); // Dialogs ignore taps right after they open.
    await timer.getByRole('button', { name: 'End of song' }).click();
    await tool('Off after song').waitFor();
    // All songs take 120 seconds.
    const { id } = await zone('Den');
    await request('POST', '/control', { zoneIds: [id], command: 'seek', position: 114 });
    await until(async () => {
      const den = await zone('Den');
      const playing = await hears('Den');
      assert(!playing || playing.now.title === songs[0] || playing.state === 'loading', 'the next song plays');
      return !den.power;
    }, 'the end of the song');
    assert.equal((await zone('Den')).sleepAt, undefined);
    await dialog('Player').getByRole('button', { name: 'Close' }).click();
    await entry('Patio').click();
  },

  'plays the tuner, saves a preset, and changes the sound': async () => {
    const patio = await zone('Patio');
    await page.getByRole('link', { name: 'Radio' }).click();
    await page.getByRole('link', { name: 'Tuner' }).click();
    await page.getByRole('textbox', { name: 'Frequency' }).fill('88.5');
    await button('Tune').click();
    await until(async () => (await hears('Patio'))?.tuner?.frequency === 88500, 'the tuner');
    assert.equal((await hears('Kitchen')).now.album, album.title);
    await button('Step up').click();
    await until(async () => (await hears('Patio'))?.tuner?.frequency === 88700, 'the next frequency');
    await button('Save preset').click();
    await dialog('Save preset').getByRole('button', { name: 'Save preset' }).click();
    await button('FM 88.70').waitFor();
    await button('FM 93.90').click();
    await until(async () => (await hears('Patio'))?.tuner?.frequency === 93900, 'the preset');
    await button('Sound in Patio').click();
    const bass = dialog('Sound').getByRole('slider', { name: 'Bass', exact: true });
    await bass.focus();
    await bass.press('ArrowRight');
    await until(async () => {
      const { controls } = await request('GET', `/zones/${patio.id}/sound`);
      return controls.find((control) => control.id === 'bass').value === 1;
    }, 'the bass');
    await button('Done').click();
    await page.getByRole('link', { name: 'Inputs' }).click();
    await button(/^Night Jazz/).click();
    // A receiver has only one player for Net Radio and yamusi's music, so this would end Kitchen's.
    await button('Play there too').waitFor();
    await button('Cancel').click();
    assert.equal((await hears('Patio')).tuner.frequency, 93900);
    assert.equal((await hears('Kitchen')).now.album, album.title);
    await button('Turn off Patio').click();
    await until(async () => !(await zone('Patio')).power, 'Patio to turn off');
    await page.getByRole('link', { name: 'Library' }).click();
  },

  'adds, plays, and deletes a station': async () => {
    // Radio Browser is on the internet, which this test must not need.
    const settings = await request('GET', '/settings');
    await request('PUT', '/settings', {
      scanEvery: settings.scanEvery,
      onlineArt: false,
      radioSearch: false,
    });
    await page.getByRole('link', { name: 'Radio' }).click();
    await page.getByRole('link', { name: 'Find stations' }).click();
    await page.getByText('Station search is off').waitFor();
    assert.equal(await page.getByRole('button', { name: /^Search in/ }).textContent(), 'Radio');
    if (!station) {
      console.log('      Skipped the stations: this computer has no address besides loopback.');
      return;
    }
    await page.getByRole('link', { name: 'My stations' }).click();
    const add = async (path, name = '') => {
      await button('Add by address').first().click();
      await dialog('Add station').getByLabel('Address').fill(station.url + path);
      await dialog('Add station').getByLabel('Name (optional)').fill(name);
      await button('Save station').click();
    };
    await add('/silent', 'Quiet FM');
    await dialog("This station doesn't answer").getByRole('button', { name: 'Save anyway' }).click();
    await button('Quiet FM').waitFor();
    station.play('Paper Moons - Tides');
    await add('/live');
    await button('Harbor FM').waitFor(); // The station's own name

    await button('Reorder').click();
    await button('Move Harbor FM').focus();
    await page.keyboard.press('ArrowUp');
    await until(async () => (await request('GET', '/stations')).items[0].name === 'Harbor FM', 'the order');
    await button('Done').click();

    await entry('Den').click();
    await button('Harbor FM').click();
    await page.getByText('Harbor FM is playing in Den').waitFor();
    await page.locator('.player').getByText('Paper Moons - Tides').waitFor();
    station.play('The Long Pier - Harbour Lights');
    await page.locator('.player').getByText('The Long Pier - Harbour Lights').waitFor();
    assert.equal((await hears('Kitchen')).now.album, album.title);
    await button('Undo').click();
    await until(async () => !(await hears('Den')), 'the silence');

    await button('More for Harbor FM').click();
    await page.getByRole('menuitem', { name: 'Delete station' }).click();
    await button('Delete station').click();
    await button('Harbor FM').waitFor({ state: 'detached' });
    await page.getByRole('link', { name: 'Library' }).click();
  },

  'announces with the microphone, and saves an announcement': async () => {
    await button('Clear').click();
    await entry('Den').click();
    const { x, y } = await button('Announce').boundingBox();
    await page.mouse.move(x + 20, y + 20);
    await page.mouse.down();
    await dialog('Announce in Den').getByText('Release to send').waitFor();
    await page.waitForTimeout(1200);
    await page.mouse.up();
    await page.getByText('Announcement is playing in Den').waitFor();
    assert.equal((await hears('Den'))?.now.kind, 'announcement');
    assert.notEqual((await hears('Kitchen'))?.now.kind, 'announcement');
    await until(async () => (await hears('Den'))?.now.kind !== 'announcement', 'the end');

    await button('Clear').click();
    await button('Announce').click();
    await page.waitForTimeout(1200);
    await button('Send').click();
    await dialog(/^Where should your announcement play/).getByRole('button', { name: /^Everywhere/ }).click();
    await button('Yes, everywhere').click(); // It plays without another tap.
    await until(async () => (await hears('Office'))?.now.kind === 'announcement', 'the announcement everywhere');
    assert.equal((await hears('Kitchen')).now.kind, 'announcement');
    await until(async () => (await hears('Kitchen'))?.now.album === album.title, 'the music after it');

    await page.getByRole('link', { name: 'Announcements' }).click();
    await button('Record').click();
    await page.waitForTimeout(1200);
    await button('Stop').click();
    await button('Listen here').click();
    await button('Save announcement').click();
    await dialog('Save announcement').getByLabel('Name').fill(hebrew.title);
    await page.keyboard.press('Enter');
    await button(`Listen to \u2068${hebrew.title}\u2069 here`).waitFor();
    await dialog('New announcement').waitFor({ state: 'detached' });
  },

  'shortens who else hears a song before the song': async () => {
    const width = () => entry('Living room').locator('.says > span').first().evaluate((song) => song.getBoundingClientRect().width);
    const { id } = await zone('Kitchen');
    const whole = await width();
    // Rounding differs, so one length could hide a song that loses a part of a pixel.
    for (const name of ['Kitchen with the large round table', 'Kitchen, pantry, and the corridor to the garden']) {
      await request('PATCH', `/zones/${id}`, { name });
      await entry('Living room').getByText(name).waitFor();
      assert(Math.abs((await width()) - whole) < 0.01, 'the song is shorter');
    }
    await request('PATCH', `/zones/${id}`, { name: 'Kitchen' });
    await entry('Kitchen').waitFor();
  },

  'saves a scene, starts it, and undoes it': async () => {
    await entry('Cooking').click();
    const before = (await zone('Kitchen')).volume;
    await button('Save as scene').click();
    const editor = dialog('New scene');
    await editor.getByText(album.title).waitFor();
    await editor.getByRole('slider', { name: 'Volume of Kitchen' }).fill('18');
    await editor.getByRole('button', { name: 'Save scene' }).click();
    await editor.getByText('Enter a name.').waitFor();
    await editor.getByRole('textbox', { name: 'Name' }).fill(hebrew.title);
    await editor.getByRole('button', { name: 'Save scene' }).click();
    await editor.waitFor({ state: 'detached' });

    await page.getByRole('link', { name: 'Home', exact: true }).click();
    await button(hebrew.title).click();
    await until(async () => (await zone('Kitchen')).volume === 18, 'the volume of the scene');
    assert.equal((await hears('Kitchen')).now.album, album.title);
    assert.equal(await hears('Den'), null);
    await button('Undo').click();
    await until(async () => (await zone('Kitchen')).volume === before, 'the volume before');
    await until(async () => (await hears('Kitchen'))?.now.album === album.title, 'the music before');
  },

  'plans a schedule, skips it, and deletes it': async () => {
    await page.getByRole('link', { name: 'Schedules' }).click();
    const plan = async (name) => {
      await button('New schedule').click();
      const editor = dialog('New schedule');
      await editor.getByRole('button', { name: 'Choose what to play' }).click();
      const picker = dialog('Choose what to play');
      await picker.getByRole('textbox', { name: 'Search' }).fill(album.title);
      await page.keyboard.press('Enter'); // It must not send the form behind the picker.
      assert.equal(await editor.getByText('Choose what to play.', { exact: true }).count(), 0);
      await picker.getByRole('button', { name: new RegExp(`^${album.title}`) }).first().click();
      await editor.getByRole('button', { name: 'Choose zones' }).click();
      await dialog('Choose zones').getByRole('button', { name: /^Den/ }).click();
      await dialog('Choose zones').getByRole('button', { name: 'Done' }).click();
      await editor.getByRole('button', { name: 'Monday' }).click();
      await editor.getByRole('textbox', { name: 'Name' }).fill(name);
      await editor.getByRole('button', { name: 'Save schedule' }).click();
      return editor;
    };
    await (await plan('Morning')).waitFor({ state: 'detached' });
    await button('More for Morning').click();
    await page.getByRole('menuitem', { name: 'Skip next time' }).click();
    await page.getByText(/^Skips/).waitFor();
    const [{ skipped, zoneIds }] = (await request('GET', '/schedules')).items;
    assert(skipped);
    assert.deepEqual(zoneIds, [(await zone('Den')).id]);

    const second = await plan('Too much');
    await second.getByText('This overlaps with Morning. Choose another time or other zones.').waitFor();
    // Over midnight, into Monday, but not into the morning.
    await second.getByRole('button', { name: 'Monday' }).click();
    await second.getByRole('button', { name: 'Sunday' }).click();
    await second.getByLabel('Start', { exact: true }).fill('23:30');
    await second.getByRole('combobox', { name: 'End' }).selectOption({ label: 'At a time' });
    await second.getByLabel('End time').fill('07:01');
    await second.getByRole('button', { name: 'Save schedule' }).click();
    await second.getByText(/^This overlaps with Morning/).waitFor();
    await second.getByLabel('End time').fill('00:30');
    await second.getByRole('button', { name: 'Save schedule' }).click();
    await second.waitFor({ state: 'detached' });

    // Somebody deletes it while this browser has it open. What was entered isn't lost.
    await button(/^Too much/).click();
    const late = (await request('GET', '/schedules')).items.find((one) => one.name === 'Too much');
    await request('DELETE', `/schedules/${late.id}`);
    await dialog('Edit schedule').getByRole('textbox', { name: 'Name' }).fill('Night');
    await dialog('Edit schedule').getByRole('button', { name: 'Save schedule' }).click();
    await button(/^Night/).waitFor();
    await button('More for Night').click();
    await page.getByRole('menuitem', { name: 'Delete schedule' }).click();
    await dialog(/Delete/).getByRole('button', { name: 'Delete schedule' }).click();
    await button('More for Night').waitFor({ state: 'detached' });

    await button('More for Morning').click();
    await page.getByRole('menuitem', { name: 'Delete schedule' }).click();
    await dialog(/Delete/).getByRole('button', { name: 'Delete schedule' }).click();
    await page.getByText('No schedules yet').waitFor();
  },

  'keeps a form that the browser closes': async () => {
    await page.getByRole('link', { name: 'Schedules' }).click();
    await button('New schedule').click();
    const editor = dialog('New schedule');
    await editor.getByRole('button', { name: 'Friday' }).click();
    // As Chrome on Android does after several Back presses, without asking the page.
    await editor.evaluate((element) => element.close());
    await dialog('Discard changes?').getByRole('button', { name: 'Cancel' }).click();
    await editor.getByRole('button', { name: 'Friday', pressed: true }).waitFor();
    await editor.getByRole('button', { name: 'Cancel' }).click();
    await editor.waitFor({ state: 'detached' });
  },

  'restores a backup': async () => {
    await page.getByRole('link', { name: 'Settings' }).click();
    await page.getByRole('link', { name: 'Backup' }).click();
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      button('Download backup').click(),
    ]);
    const buffer = await readFile(await download.path());
    await request('PATCH', `/zones/${(await zone('Den')).id}`, { name: 'Cellar' });
    await entry('Cellar').waitFor();
    for (const kind of ['scenes', 'announcements']) {
      const [{ id }] = (await request('GET', `/${kind}`)).items;
      await request('DELETE', `/${kind}/${id}`);
    }
    const restore = async (name, buffer) => {
      await page.locator('main input[type=file]').setInputFiles({ name, mimeType: 'application/zip', buffer });
      await dialog(`Restore ${name}?`).getByRole('button', { name: 'Restore backup' }).click();
    };
    const damaged = Buffer.from(buffer);
    damaged[buffer.length >> 1] ^= 0xff;
    await restore('damaged.zip', damaged);
    await page.getByText(/Choose another file/).waitFor();
    await entry('Cellar').waitFor();

    const { now } = await hears('Kitchen');
    await restore('mine.zip', buffer);
    await page.getByText('Backup restored').waitFor();
    await entry('Den').waitFor();
    assert.equal((await hears('Kitchen')).now.album, now.album);
    for (const kind of ['scenes', 'announcements']) {
      assert.deepEqual((await request('GET', `/${kind}`)).items.map(({ name }) => name), [hebrew.title]);
    }
    await page.getByRole('heading', { name: 'Copies before restores' }).waitFor();
    await page.getByRole('link', { name: 'Library' }).click();
  },

  'tests receivers, refuses commands meanwhile, and gives the music back': async () => {
    const { now } = await hears('Kitchen');
    await page.getByRole('link', { name: 'Settings' }).click();
    await page.getByRole('link', { name: /Receivers and zones/ }).click();
    await button('Test receivers').click();
    await button('Start test').click();
    const asks = page.getByRole('heading', { name: /^Do you hear quiet beeps in / });
    await asks.waitFor({ timeout: 60_000 });

    await page.getByRole('link', { name: 'Home', exact: true }).click();
    await page.getByText('The receiver test has a question.').waitFor();
    await page.getByRole('button', { name: /^Resume / }).click();
    await page.getByText('A receiver test is running. Stop it, or wait until it ends.').waitFor();
    await page.getByRole('link', { name: 'Answer' }).click();
    await button('Yes').click();
    await asks.waitFor({ state: 'detached' });
    await page.reload(); // The server knows everything.
    await page.locator('main').getByText('Hear it').waitFor();

    await button('Stop test').click();
    await page.getByRole('heading', { name: 'Test stopped' }).waitFor({ timeout: 30_000 });
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      button('Download report').click(),
    ]);
    assert.equal(download.suggestedFilename(), 'yamusi-receiver-test.txt');
    const report = await readFile(await download.path(), 'utf8');
    assert.match(report, /pass +Hear it/);
    assert.doesNotMatch(report, /127\.0\.0|Kitchen|Living room/);
    await button('Copy report').click();
    await page.getByText('Report copied').waitFor();
    await page.locator('main').getByRole('button', { name: /^Resume / }).click();
    await until(async () => (await hears('Kitchen'))?.now.album === now.album, 'the music after the test');
    await page.getByRole('link', { name: 'Library' }).click();
  },

  'moves music to another zone, and back': async () => {
    const before = await hears('Kitchen');
    if ((await pressed('Cooking')) !== 'true') await entry('Cooking').click();
    await button(/open player/).click();
    await dialog('Player').getByRole('button', { name: 'Move', exact: true }).click();
    const where = page.getByRole('dialog', { name: /^Move .* to…$/ });
    await page.waitForTimeout(400); // Dialogs ignore taps right after they open.
    await where.getByRole('button', { name: /^Den/ }).click();
    await where.getByRole('button', { name: 'Move to Den' }).click();
    await page.getByText(/ moved to .*Den/).waitFor();
    await until(async () => (await hears('Den'))?.id === before.id, 'the music in the Den');
    assert.equal(await hears('Kitchen'), null);
    assert.equal(await pressed('Den'), 'true');
    const there = await hears('Den');
    assert.equal(there.now.title, before.now.title);
    assert.equal(there.queue.length, before.queue.length);
    await dialog('Player').getByRole('button', { name: 'Undo' }).click();
    await until(async () => (await hears('Kitchen'))?.now.title === before.now.title, 'the music in the kitchen');
    assert.equal(await hears('Den'), null);
    await dialog('Player').getByRole('button', { name: 'Close' }).click();
    await until(async () => (await pressed('Cooking')) === 'true', 'the old zones');
  },

  'returns to the same place with Back': async () => {
    await page.setViewportSize({ width: 1100, height: 420 });
    const main = page.locator('main');
    // The app hears of it a frame later, and a person can't tap sooner.
    await main.evaluate(async (element) => {
      const heard = new Promise((done) => element.addEventListener('scroll', done, { once: true }));
      element.scrollTop = 80;
      await heard;
    });
    // Playwright's own click would scroll the link into view first.
    await page.getByRole('link', { name: album.title }).evaluate((link) => link.click());
    await page.getByRole('heading', { name: album.title }).waitFor();
    assert.equal(await main.evaluate((element) => element.scrollTop), 0);
    await page.goBack();
    await until(async () => (await main.evaluate((element) => element.scrollTop)) === 80, 'the place');
  },

  'works on a phone': async () => {
    const { cookies } = await context.storageState();
    const phone = await browser.newContext({
      viewport: { width: 390, height: 844 },
      hasTouch: true,
      isMobile: true,
      storageState: { cookies, origins: [] },
    });
    phone.setDefaultTimeout(15_000);
    page = await open(phone);
    const paths = ['/', '/library/albums', '/library/songs', '/playlists', '/radio', '/radio/tuner', '/queue'];
    for (const path of [...paths, '/inputs', '/scenes', '/schedules', '/announcements', '/settings', '/settings/folders/unreadable', '/settings/backup', '/settings/receivers/test']) {
      await page.goto(yamusi.url + path);
      await page.getByRole('heading', { level: 1 }).waitFor();
      const extra = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
      assert(extra <= 0, `${path} is ${extra}px too wide`);
    }
    await button('Choose zones').tap();
    await dialog('Zones').waitFor();
    await entry('Cooking').tap();
    await scrollFromSlider(phone, 'Volume of Kitchen');
    await button('Done').tap();
    await button('Zones: Cooking').waitFor();
    await button(/open player/).tap();
    await dialog('Player').getByRole('heading', { name: songs[0] }).waitFor();
    await page.setViewportSize({ width: 844, height: 390 }); // Held sideways
    const lowest = dialog('Player').getByRole('button', { name: 'Sleep timer' });
    await dialog('Player').evaluate((element) => Promise.all(element.getAnimations().map((one) => one.finished)));
    for (const part of [dialog('Player').locator('.art'), lowest]) {
      const cut = await part.evaluate((element) => {
        element.scrollIntoView({ block: 'end' });
        const [part, room] = [element, element.closest('.body')].map((one) => one.getBoundingClientRect());
        return Math.max(room.top - part.top, part.bottom - room.bottom);
      });
      assert(cut <= 1, `the player cuts off ${cut}px`);
    }
    await page.setViewportSize({ width: 320, height: 640 }); // The smallest phone
    const cutTools = await dialog('Player').locator('.tools').evaluate((tools) =>
      [tools, ...tools.querySelectorAll('.tool')].filter((one) => one.scrollWidth > one.clientWidth).map((one) => one.textContent),
    );
    assert.deepEqual(cutTools, [], 'tools of the player are too narrow');
    await page.setViewportSize({ width: 390, height: 844 });
    await dialog('Player').getByRole('button', { name: 'Pause Cooking' }).tap();
    await until(async () => !(await hears('Kitchen')), 'the pause');
    await button('Close').tap();
    await button('Queue').tap();
    await page.getByRole('heading', { name: 'Queue', level: 1 }).waitFor();
    await page.getByRole('link', { name: 'Library' }).tap();
    await page.getByRole('heading', { name: 'Library', level: 1 }).waitFor();
    const magnifier = page.getByRole('link', { name: 'Search' });
    await magnifier.tap();
    const field = page.getByRole('textbox', { name: 'Search' });
    await field.fill(album.title);
    await button('Search in: Library').waitFor();
    await page.getByRole('link', { name: album.title, exact: true }).tap();
    await page.getByRole('heading', { name: album.title }).waitFor();
    await page.goBack();
    await page.getByRole('link', { name: album.title, exact: true }).waitFor();
    await magnifier.tap();
    assert.equal(await field.inputValue(), album.title);
    await button('More pages').tap();
    await page.getByRole('menuitem', { name: 'Settings' }).tap();
    await page.getByRole('heading', { name: 'Settings', level: 1 }).waitFor();
  },

  // The last step, because it stops yamusi.
  async 'shows its own page when the installed app is away from home'() {
    await page.evaluate(() => navigator.serviceWorker.ready.then(() => undefined));
    const manifest = await (await context.request.get(`${yamusi.url}/manifest.webmanifest`)).json();
    for (const { src, url } of [...manifest.icons, ...manifest.shortcuts]) {
      assert((await context.request.get(yamusi.url + (src ?? url))).ok(), `the manifest names ${src ?? url}`);
    }
    await yamusi.stop(); // Playwright's offline mode doesn't reach service workers.
    await page.goto(`${yamusi.url}/settings`);
    await page.getByRole('heading', { name: "Can't reach yamusi" }).waitFor();
    assert(await page.locator('img').evaluate((image) => image.naturalWidth > 0), 'its picture is missing');
    errors.length = 0; // The live updates failed, as they should.
  },
};

let failed = false;
try {
  await start();
  for (const [name, run] of Object.entries(steps)) {
    await run();
    assert.deepEqual(errors, [], 'the browser reports errors');
    console.log(`ok    ${name}`);
  }
} catch (error) {
  failed = true;
  const picture = join(tmpdir(), 'yamusi-e2e.png');
  await page?.screenshot({ path: picture }).catch(() => {});
  console.error('FAILED', error);
  console.error(`The page: ${picture}\nThe end of the log:\n${yamusi.log().slice(-2000)}`);
} finally {
  await browser?.close();
  station?.stop();
  await yamusi.stop();
}
process.exit(failed ? 1 : 0);
