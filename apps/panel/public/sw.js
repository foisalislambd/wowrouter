/* WowRouter panel service worker — app shell only.
 *
 * Strategy:
 * - Navigations: network-first, falling back to the cached shell when the
 *   router is unreachable, so a panel upgrade is never masked by a stale page.
 * - Same-origin static assets (hashed JS/CSS, fonts, images): cache-first;
 *   Vite content-hashes them, so a cached copy is immutable.
 * - API and router endpoints (/api, /v1, /health, /metrics, /livez, /readyz,
 *   /mcp, /a2a) and anything non-GET or cross-origin: network only, never
 *   cached — responses can carry keys, usage and account state.
 *
 * Bump CACHE_VERSION when this file's strategy changes; old caches are
 * deleted on activate.
 */
const CACHE_VERSION = "wowrouter-panel-v1";
const NETWORK_ONLY_PREFIXES = ["/api/", "/v1/", "/mcp", "/a2a"];
const NETWORK_ONLY_PATHS = new Set(["/health", "/metrics", "/livez", "/readyz"]);

self.addEventListener("install", (event) => {
  event.waitUntil(
    caches
      .open(CACHE_VERSION)
      .then((cache) => cache.add("/"))
      .then(() => self.skipWaiting())
      .catch(() => self.skipWaiting()),
  );
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches
      .keys()
      .then((keys) => Promise.all(keys.filter((key) => key !== CACHE_VERSION).map((key) => caches.delete(key))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener("fetch", (event) => {
  const { request } = event;
  if (request.method !== "GET") return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;
  if (NETWORK_ONLY_PATHS.has(url.pathname) || NETWORK_ONLY_PREFIXES.some((prefix) => url.pathname.startsWith(prefix))) {
    return; // network only: do not intercept
  }

  if (request.mode === "navigate") {
    event.respondWith(
      fetch(request)
        .then((response) => {
          const copy = response.clone();
          caches.open(CACHE_VERSION).then((cache) => cache.put("/", copy));
          return response;
        })
        .catch(() => caches.match("/").then((cached) => cached ?? Response.error())),
    );
    return;
  }

  const isStaticAsset = ["script", "style", "font", "image"].includes(request.destination);
  if (!isStaticAsset) return;
  event.respondWith(
    caches.match(request).then(
      (cached) =>
        cached ??
        fetch(request).then((response) => {
          if (response.ok) {
            const copy = response.clone();
            caches.open(CACHE_VERSION).then((cache) => cache.put(request, copy));
          }
          return response;
        }),
    ),
  );
});
