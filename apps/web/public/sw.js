/* Offline shell only. Never cache authenticated API responses. */
const CACHE = "skiff-shell-v24";
self.addEventListener("install", (event) =>
  event.waitUntil(
    caches
      .open(CACHE)
      .then((cache) =>
        cache.addAll(["./", "./favicon.svg", "./favicon.ico", "./favicon-16.png", "./favicon-32.png", "./favicon-48.png",
          "./apple-touch-icon.png", "./apple-touch-icon-dark.png", "./apple-touch-icon-light.png", "./icon.svg", "./icon-dark.svg", "./icon-light.svg", "./icon-192.png", "./icon-512.png",
          "./icon-dark-192.png", "./icon-dark-512.png", "./icon-light-192.png", "./icon-light-512.png", "./icon-maskable-192.png", "./icon-maskable-512.png",
          "./icon-maskable-192-dark.png", "./icon-maskable-512-dark.png", "./icon-maskable-192-light.png", "./icon-maskable-512-light.png", "./manifest.webmanifest", "./theme-init.js"]),
      )
      .then(async () => {
        // Precache both PNG sizes from the packaged catalogue, including avatars
        // the user has not selected yet. All paths are relative to the scope.
        const cache = await caches.open(CACHE);
        const manifest = await fetch(new URL("./flat-avatars/manifest.json", self.registration.scope));
        if (!manifest.ok) throw Error("Avatar catalogue unavailable");
        const catalogue = await manifest.json();
        await cache.addAll(["./jelly-avatar/editor.html", "./jelly-avatar/first-pai.png", "./flat-avatars/manifest.json",
          ...[...catalogue.avatars, ...catalogue.retiredAvatars, catalogue.exclusiveAvatar].flatMap(avatar => ["./flat-avatars/" + avatar.png256, "./flat-avatars/" + avatar.png512])]);
      })
      .then(() => self.skipWaiting()),
  ),
);
self.addEventListener("activate", (event) =>
  event.waitUntil(
    caches
      .keys()
      .then((keys) =>
        Promise.all(
          keys
            .filter((key) => key.startsWith("skiff-shell-") && key !== CACHE)
            .map((key) => caches.delete(key)),
        ),
      )
      .then(() => self.clients.claim()),
  ),
);
self.addEventListener("fetch", (event) => {
  const request = event.request;
  const url = new URL(request.url);
  const scope = new URL(self.registration.scope).pathname;
  const path = url.pathname.slice(scope.length);
  const jelly = path === "jelly-avatar/editor.html" || path === "jelly-avatar/first-pai.png";
  // A root worker also sees Identity, Gateway and protected documents.
  // Cache only the public shell and known static assets; never SPA-fallback
  // another navigation (including a future API route) to the workspace.
  if (
    request.method !== "GET" ||
    url.origin !== self.location.origin ||
    !url.pathname.startsWith(scope) ||
    (path && !jelly && !/^(?:assets\/|flat-avatars\/|soft-avatars\/|(?:theme-init\.js|manifest\.webmanifest|(?:icon|favicon|apple-touch-icon)[a-z0-9-]*\.(?:svg|png|ico))$)/.test(path)) ||
    url.searchParams.has("code") || url.searchParams.has("error") ||
    !jelly && !["script", "style", "image", "font", "document", "manifest"].includes(
      request.destination,
    )
  )
    return;
  if (jelly || path.startsWith("flat-avatars/")) {
    event.respondWith(caches.open(CACHE).then(async cache => {
      const hit = await cache.match(request);
      if (hit) return hit;
      const response = await fetch(request);
      if (response.ok) await cache.put(request, response.clone());
      return response;
    }));
    return;
  }
  event.respondWith(
    fetch(request)
      .then((response) => {
        if (response.ok) {
          const copy = response.clone();
          caches.open(CACHE).then((cache) => cache.put(request, copy));
        }
        return response;
      })
      .catch(() =>
        caches
          .match(request)
          .then(
            async (response) =>
              response ||
              (request.mode === "navigate"
                ? await caches.match("./")
                : undefined) ||
              Response.error(),
          ),
      ),
  );
});
