// Cache the app shell for this build. Keep the server key and chat data out of the cache.
const cacheName = 'seagull-shell-__VERSION__'
const assets = [/* ASSETS */]
const shell = ['/', '/manifest.webmanifest', '/icon-192.png', '/icon-512.png', ...assets]
self.addEventListener('install', event => {
  event.waitUntil(caches.open(cacheName).then(cache => cache.addAll(shell)))
})
self.addEventListener('activate', event => {
  event.waitUntil((async () => {
    for (const key of await caches.keys()) {
      if (key.startsWith('seagull-shell-') && key !== cacheName) await caches.delete(key)
    }
    await self.clients.claim()
  })())
})
self.addEventListener('fetch', event => {
  const url = new URL(event.request.url)
  if (event.request.method !== 'GET' || url.origin !== location.origin || !shell.includes(url.pathname)) return
  event.respondWith(caches.open(cacheName).then(async cache =>
    (await cache.match(url.pathname)) || fetch(event.request)))
})
