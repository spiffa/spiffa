// Spiffa's service worker. It keeps the app shell, and when the Spiffa server is
// not running it answers page loads with a page that says how to start it.
// The server fills in the cache name and the list of shell files.
const CACHE = "__CACHE__";
const SHELL = __SHELL__;
const OFFLINE = "/offline.html";

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches
      .open(CACHE)
      .then((cache) => cache.addAll(SHELL))
      .then(() => self.skipWaiting()),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((key) => key !== CACHE).map((key) => caches.delete(key))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener("fetch", (event) => {
  const { request } = event;
  const url = new URL(request.url);
  // reviews and comments always come from the server
  if (request.method !== "GET" || url.origin !== self.location.origin || url.pathname.startsWith("/api/")) return;
  if (request.mode === "navigate") {
    event.respondWith(fetch(request).catch(() => caches.match(OFFLINE)));
    return;
  }
  // the server's copy first, so a new build shows at once; the cached one when it is not running
  event.respondWith(fetch(request).catch(async () => (await caches.match(request)) || Response.error()));
});
