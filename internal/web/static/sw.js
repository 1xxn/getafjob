// Service worker: push messages (#31), and a page of our own while there is no connection. Nothing else is kept.
const OFFLINE = 'offline-1';

self.addEventListener('install', (event) => {
  event.waitUntil(keepOffline().then(() => self.skipWaiting()));
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys().then((names) => Promise.all(names.filter((n) => n !== OFFLINE).map((n) => caches.delete(n))))
      .then(() => self.clients.claim())
  );
});

// keepOffline stores the page with the files it needs.
async function keepOffline() {
  const cache = await caches.open(OFFLINE);
  const page = await fetch('/offline', { cache: 'no-store' });
  if (!page.ok) return;
  const html = await page.clone().text();
  const files = [...html.matchAll(/(?:href|src)="(\/static\/[^"]+\.(?:css|svg)[^"]*)"/g)].map((m) => m[1]);
  await Promise.all([cache.put('/offline', page), ...files.map((f) => cache.add(f))]);
}

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.mode === 'navigate') {
    event.respondWith(fetch(req).catch(async () => (await caches.match('/offline')) || Response.error()));
  } else if (req.method === 'GET' && new URL(req.url).pathname.startsWith('/static/')) {
    event.respondWith(fetch(req).catch(async () => (await caches.match(req)) || Response.error()));
  }
});

self.addEventListener('push', (event) => {
  let data = { title: 'getafjob', body: 'Your turn: an application needs your attention.', url: '/' };
  if (event.data) {
    try {
      data = Object.assign(data, event.data.json());
    } catch (_) {
      data.body = event.data.text();
    }
  }
  event.waitUntil(
    self.registration.showNotification(data.title, {
      body: data.body,
      icon: '/static/icon.svg',
      data: { url: data.url },
    })
  );
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const url = (event.notification.data && event.notification.data.url) || '/';
  event.waitUntil(
    clients.matchAll({ type: 'window', includeUncontrolled: true }).then((windowClients) => {
      for (const client of windowClients) {
        if (client.url.includes(url) && 'focus' in client) {
          return client.focus();
        }
      }
      if (clients.openWindow) {
        return clients.openWindow(url);
      }
    })
  );
});
