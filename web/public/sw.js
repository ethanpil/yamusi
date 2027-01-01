// Shows a page of its own when the installed app can't reach yamusi, such as away from home. Everything
// else goes to the server as without this, so nobody ever sees an old version of the app.
//
// Change the name of the cache when one of the files changes.
const cacheName = 'offline-2';
const page = '/offline.html';
// The app itself asks for some of these files without the "?offline", and gets them from the server.
const files = ['/offline.css?offline', '/icon.svg?offline', '/theme.js?offline'];
/** Away from home, a request to an address there can hang for minutes. */
const patienceMs = 10_000;

self.addEventListener('install', (event) => {
  event.waitUntil(
    caches
      .open(cacheName)
      .then((cache) => cache.addAll([page, ...files].map((file) => new Request(file, { cache: 'reload' }))))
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
  const { pathname, search, origin } = new URL(request.url);
  if (request.method !== 'GET' || origin !== self.location.origin) return;
  if (files.includes(pathname + search)) event.respondWith(saved(request));
  // Downloads and pictures that open by themselves are navigations, too.
  else if (request.mode === 'navigate' && !/^\/(api|media)\//.test(pathname)) event.respondWith(visit(request));
});

/** The page is on the screen because the server doesn't answer, so its files must not wait for that. */
async function saved(request) {
  return (await caches.match(request)) ?? fetch(request);
}

async function visit(request) {
  let timer;
  const late = new Promise((_, reject) => {
    timer = setTimeout(() => reject(new Error('no answer')), patienceMs);
  });
  try {
    return await Promise.race([fetch(request), late]);
  } catch (error) {
    const instead = await caches.match(page);
    if (instead) return instead;
    throw error;
  } finally {
    clearTimeout(timer);
  }
}
