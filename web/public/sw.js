// Shows a page of its own when the installed app can't reach yamusi, such as away from home. Everything
// else goes to the server as without this, so nobody ever sees an old version of the app.
//
// Change the name of the cache when one of the files changes.
const cacheName = 'offline-1';
const page = '/offline.html';
const files = [page, '/offline.css', '/icon.svg', '/theme.js'];
/** Away from home, a request to an address there can hang for minutes. */
const patienceMs = 10_000;

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches
      .open(cacheName)
      .then((cache) => cache.addAll(files.map((file) => new Request(file, { cache: 'reload' }))))
      .then(() => self.skipWaiting()),
  );
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((names) => Promise.all(names.filter((name) => name !== cacheName).map((name) => caches.delete(name))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener('fetch', (event) => {
  const { request } = event;
  const { pathname, origin } = new URL(request.url);
  if (request.method !== 'GET' || origin !== self.location.origin) return;
  // Downloads and pictures that open by themselves are navigations, too.
  if (pathname.startsWith('/api/') || pathname.startsWith('/media/')) return;
  if (request.mode === 'navigate') event.respondWith(answer(request, page));
  else if (files.includes(pathname)) event.respondWith(answer(request, pathname));
});

async function answer(request, file) {
  let timer;
  const late = new Promise((_, reject) => {
    timer = setTimeout(() => reject(new Error('no answer')), patienceMs);
  });
  try {
    return await Promise.race([fetch(request), late]);
  } catch (error) {
    const saved = await caches.match(file);
    if (saved) return saved;
    throw error;
  } finally {
    clearTimeout(timer);
  }
}
