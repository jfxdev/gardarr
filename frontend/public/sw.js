const CACHE_NAME = 'gardarr-v5';
const NOTIFICATION_ICON = '/pwa/v2/notification.png';
const NOTIFICATION_BADGE = '/pwa/v2/badge.png';
const STATIC_ASSETS = [
  '/logo.ico?v=2',
  '/logo-192.png?v=2',
  '/logo-512.png?v=2',
  '/logo-512-maskable.png?v=2',
  '/apple-touch-icon.png?v=2',
  '/pwa/v2/shortcut-add.png',
  '/pwa/v2/shortcut-torrents.png',
  '/pwa/v2/shortcut-history.png',
  NOTIFICATION_ICON,
  NOTIFICATION_BADGE,
];

// Install event - cache static assets. Do NOT skipWaiting here: the new worker
// stays in "waiting" so the app can surface an update prompt and activate it on
// demand via the SKIP_WAITING message below.
globalThis.addEventListener('install', (event) => {
  event.waitUntil(
    caches.open(CACHE_NAME)
      .then((cache) => {
        return cache.addAll(STATIC_ASSETS);
      })
  );
});

// Allow the page to trigger activation of the waiting worker.
// Same-origin check: a service worker can receive messages from any client
// its scope covers, so verify the sender before acting on it.
globalThis.addEventListener('message', (event) => {
  if (event.origin !== globalThis.location.origin) return;
  if (event.data && event.data.type === 'SKIP_WAITING') {
    globalThis.skipWaiting();
  }
});

// Activate event - cleanup old caches
globalThis.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys().then((cacheNames) => {
      return Promise.all(
        cacheNames
          .filter((name) => name.startsWith('gardarr-v') && name !== CACHE_NAME)
          .map((name) => caches.delete(name))
      );
    }).then(() => globalThis.clients.claim())
  );
});

// Fetch event - network first for API, cache first for assets
globalThis.addEventListener('fetch', (event) => {
  const { request } = event;
  const url = new URL(request.url);

  // Skip non-GET requests
  if (request.method !== 'GET') return;

  // Skip chrome-extension and other non-http(s) requests
  if (url.origin !== globalThis.location.origin) return;

  // Current permissions and device data must come from the server.
  if (request.cache === 'no-store' || url.pathname === '/manifest.json' ||
      url.pathname.startsWith('/v1/profile/push')) return;

  // The HTML shell must always come from the network so a deployed page is
  // never held by the service worker. Keep caching versioned assets below.
  if (request.mode === 'navigate' || url.pathname === '/' || url.pathname === '/index.html') {
    event.respondWith(fetch(request));
    return;
  }

  // API requests - network first
  if (url.pathname.startsWith('/v1/')) {
    event.respondWith(
      fetch(request)
        .then((response) => {
          // Clone and cache successful responses
          if (response.ok) {
            const responseClone = response.clone();
            caches.open(CACHE_NAME).then((cache) => {
              cache.put(request, responseClone);
            });
          }
          return response;
        })
        .catch(() => {
          // Fallback to cache if network fails
          return caches.match(request).then((cachedResponse) => {
            if (cachedResponse) {
              return cachedResponse;
            }
            // No cache available - return 503 Service Unavailable
            return new Response(
              JSON.stringify({ error: 'Service unavailable - offline and no cached data' }),
              {
                status: 503,
                statusText: 'Service Unavailable',
                headers: { 'Content-Type': 'application/json' }
              }
            );
          });
        })
    );
    return;
  }

  // Static assets - cache first, then network
  event.respondWith(
    caches.match(request).then((cachedResponse) => {
      if (cachedResponse) {
        // Return cached version and update cache in background
        fetch(request).then((response) => {
          if (response.ok) {
            caches.open(CACHE_NAME).then((cache) => {
              cache.put(request, response);
            });
          }
        }).catch(() => {});
        return cachedResponse;
      }

      // Not in cache - fetch from network
      return fetch(request).then((response) => {
        if (response.ok) {
          const responseClone = response.clone();
          caches.open(CACHE_NAME).then((cache) => {
            cache.put(request, responseClone);
          });
        }
        return response;
      });
    })
  );
});

const PUSH_MESSAGES = {
  'en-US': {
    completed: 'A download finished.',
    error: 'A torrent needs attention.',
    added: 'A torrent was added.',
    removed: 'A torrent was removed.',
    state: 'A torrent changed state.',
    fallback: 'You have a new torrent update.',
  },
  'pt-BR': {
    completed: 'Um download foi concluído.',
    error: 'Um torrent precisa de atenção.',
    added: 'Um torrent foi adicionado.',
    removed: 'Um torrent foi removido.',
    state: 'Um torrent mudou de estado.',
    fallback: 'Você tem uma atualização de torrent.',
  },
};
const UUID = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/i;

globalThis.addEventListener('push', (event) => {
  let payload;
  try {
    payload = event.data?.json();
  } catch {
    payload = null;
  }
  const messages = payload?.locale === 'pt-BR' ? PUSH_MESSAGES['pt-BR'] : PUSH_MESSAGES['en-US'];
  const body = Object.hasOwn(messages, payload?.kind) ? messages[payload.kind] : messages.fallback;
  const eventID = typeof payload?.event_id === 'string' && UUID.test(payload.event_id)
    ? payload.event_id
    : undefined;
  event.waitUntil(globalThis.registration.showNotification('Gardarr', {
    body: typeof payload?.name === 'string' && payload.name ? body + '\n' + payload.name : body,
    icon: NOTIFICATION_ICON,
    badge: NOTIFICATION_BADGE,
    tag: eventID,
    data: { eventID },
  }));
});

globalThis.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const eventID = event.notification.data?.eventID;
  const target = new URL('/torrents', globalThis.location.origin);
  if (typeof eventID === 'string' && UUID.test(eventID)) {
    target.searchParams.set('event', eventID);
  }
  event.waitUntil((async () => {
    const windows = await globalThis.clients.matchAll({ type: 'window', includeUncontrolled: true });
    const candidate = windows.find((client) => client.url === target.href)
      ?? windows.find((client) => new URL(client.url).origin === target.origin);
    if (candidate) {
      try {
        const client = candidate.url === target.href ? candidate : await candidate.navigate(target.href);
        if (client) {
          await client.focus();
          return;
        }
      } catch {
        // The target window may have closed between matchAll and navigate.
      }
    }
    await globalThis.clients.openWindow(target.href);
  })());
});
