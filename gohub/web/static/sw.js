// LANHub service worker: shows pushed alerts and opens the right page when
// one is tapped. It caches nothing; the hub's pages are always live.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', e => e.waitUntil(self.clients.claim()));

self.addEventListener('push', e => {
    let m = {};
    try { m = e.data.json(); } catch (err) { /* show the fallback */ }
    e.waitUntil(Promise.all([
        self.registration.showNotification(m.title || 'LANHub', {
            body: m.body || '',
            icon: '/static/icon-192.png',
            data: { url: m.url || '/notifications' },
        }),
        // Open tabs update their bell at once.
        self.clients.matchAll({ type: 'window' }).then(list => list.forEach(c => c.postMessage('lanhub-alert'))),
    ]));
});

self.addEventListener('notificationclick', e => {
    e.notification.close();
    const url = new URL(e.notification.data.url, self.location.origin).href;
    e.waitUntil(self.clients.matchAll({ type: 'window' }).then(list => {
        for (const c of list) {
            if ('navigate' in c) return c.focus().then(() => c.navigate(url));
        }
        return self.clients.openWindow(url);
    }));
});
