/* Never cache authenticated API responses. */
const CACHE = "skiff-shell-v26";
self.addEventListener("install", (event) => event.waitUntil(
  caches.open(CACHE).then(async cache => {
    const catalogue = new URL("./flat-avatars/manifest.json", self.registration.scope);
    await cache.addAll(["./", "./favicon.svg", "./favicon.ico", "./favicon-16.png", "./favicon-32.png", "./favicon-48.png",
      "./apple-touch-icon.png", "./apple-touch-icon-dark.png", "./apple-touch-icon-light.png", "./icon.svg", "./icon-dark.svg", "./icon-light.svg", "./icon-192.png", "./icon-512.png",
      "./icon-dark-192.png", "./icon-dark-512.png", "./icon-light-192.png", "./icon-light-512.png", "./icon-maskable-192.png", "./icon-maskable-512.png",
      "./icon-maskable-192-dark.png", "./icon-maskable-512-dark.png", "./icon-maskable-192-light.png", "./icon-maskable-512-light.png", "./manifest.webmanifest", "./theme-init.js",
      "./flat-avatars/manifest.json", "./jelly-avatar/editor.html", "./jelly-avatar/first-pai.png"]);
    const manifest = await cache.match(catalogue);
    if (!manifest?.ok) throw Error("Avatar catalogue unavailable");
    const {files} = await manifest.json();
    await cache.addAll(Object.keys(files).filter(path => path.startsWith("png-256/"))
      .map(path => "./flat-avatars/" + path + "?v=" + files[path].sha256));
    return self.skipWaiting();
  }),
));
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
self.addEventListener("message", event => {
  if (event.data === "claim-video") event.waitUntil(self.clients.claim());
});
// A native video element cannot set Authorization. Only its owning page can
// answer a seek. No account, file identifier, or credential lives here.
async function videoResponse({clientId, request}) {
  const client = await self.clients.get(clientId);
  if (!client || request.signal.aborted) return Response.error();
  const {port1, port2} = new MessageChannel();
  return new Promise(resolve => {
    const stop = () => {
      port1.postMessage("cancel");
      finish(Response.error());
    };
    const timer = setTimeout(stop, 30000);
    function finish(response) {
      clearTimeout(timer);
      request.signal.removeEventListener("abort", stop);
      port1.close();
      resolve(response);
    }
    request.signal.addEventListener("abort", stop, {once:true});
    port1.onmessage = ({data}) => finish(new Response(data.body, data));
    client.postMessage({video:request.url, range:request.headers.get("Range")}, [port2]);
  });
}

self.addEventListener("fetch", (event) => {
  const request = event.request;
  const url = new URL(request.url);
  const scope = new URL(self.registration.scope).pathname;
  const path = url.pathname.slice(scope.length);
  if (request.headers.has("Authorization")) return;
  if (request.method === "GET" && request.destination === "video" &&
      url.origin === self.location.origin && url.pathname.startsWith(scope) &&
      /^__file_video__\/[a-f0-9-]{36}$/.test(path)) {
    event.respondWith(videoResponse(event));
    return;
  }
  const jelly = path === "jelly-avatar/editor.html" || path === "jelly-avatar/first-pai.png";
  // A root worker also sees Identity, Gateway and protected documents.
  // Cache only the public shell and known static assets; never SPA-fallback
  // another navigation (including a future API route) to the workspace.
  if (
    request.method !== "GET" || request.headers.has("Range") ||
    url.origin !== self.location.origin ||
    !url.pathname.startsWith(scope) ||
    (path && !jelly && !/^(?:assets\/|flat-avatars\/|soft-avatars\/|(?:theme-init\.js|manifest\.webmanifest|(?:icon|favicon|apple-touch-icon)[a-z0-9-]*\.(?:svg|png|ico))$)/.test(path)) ||
    url.searchParams.has("code") || url.searchParams.has("error") ||
    url.searchParams.has("invite") || url.searchParams.has("pending_invite_ticket") ||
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
