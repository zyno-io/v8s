// v8s service worker: makes the installed app open without a network, and nothing else.
//
// It never answers for the agent (API, WebSocket, sign-in) and stores no cluster data. Online, the page itself always comes
// from the network, so a cached page can never run against a newer agent. Offline, the last page is served and the app
// shows its own "can't reach the agent" screen with Retry instead of the browser's error page.
const CACHE = 'v8s-shell-1';
const MAX_ASSETS = 80;

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', e =>
    e.waitUntil(
        caches
            .keys()
            .then(ks => Promise.all(ks.filter(k => k !== CACHE).map(k => caches.delete(k))))
            .then(() => self.clients.claim())
    )
);

const SHELL = new URL('./', self.registration.scope).href;

async function put(key, res) {
    const c = await caches.open(CACHE);
    await c.put(key, res);
    // Old releases' bundles: drop the oldest once there are more than a few releases' worth.
    const keys = await c.keys();
    const assets = keys.filter(k => new URL(k.url).pathname.includes('/assets/'));
    for (const k of assets.slice(0, Math.max(0, assets.length - MAX_ASSETS))) await c.delete(k);
}

// Cache writes never hold up the response: they run after it, kept alive by waitUntil.
async function page(e) {
    const req = e.request;
    try {
        const res = await fetch(req);
        // Only the app page itself: a redirect (to sign-in) or an error is passed through untouched and not kept.
        if (res.ok && res.type === 'basic' && !res.redirected && (res.headers.get('content-type') || '').includes('text/html'))
            e.waitUntil(put(SHELL, res.clone()));
        return res;
    } catch (err) {
        const cached = await caches.match(SHELL);
        if (cached) return cached;
        throw err;
    }
}

async function asset(e) {
    const req = e.request;
    const cached = await caches.match(req);
    if (cached) return cached;
    const res = await fetch(req);
    if (res.ok && res.type === 'basic') e.waitUntil(put(req, res.clone()));
    return res;
}

self.addEventListener('fetch', e => {
    const req = e.request;
    if (req.method !== 'GET') return;
    const url = new URL(req.url);
    if (url.origin !== self.location.origin) return;
    if (req.mode === 'navigate') e.respondWith(page(e));
    // content-hashed by the build, so a cached copy is always the right one
    else if (url.pathname.includes('/assets/')) e.respondWith(asset(e));
});
