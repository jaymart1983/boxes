const CACHE_NAME = 'moving-shell-v1';
const SHELL_URLS = ['/', '/manifest.webmanifest', '/icons/icon-192.png'];

self.addEventListener('install', (event) => {
	event.waitUntil(
		caches
			.open(CACHE_NAME)
			.then((cache) => cache.addAll(SHELL_URLS))
			.then(() => self.skipWaiting())
	);
});

self.addEventListener('activate', (event) => {
	event.waitUntil(
		caches
			.keys()
			.then((keys) =>
				Promise.all(keys.filter((k) => k !== CACHE_NAME).map((k) => caches.delete(k)))
			)
			.then(() => self.clients.claim())
	);
});

self.addEventListener('fetch', (event) => {
	const req = event.request;
	if (req.method !== 'GET') return;
	const url = new URL(req.url);
	if (url.origin !== self.location.origin) return;
	// Never intercept auth, OAuth, MCP, or API traffic
	if (
		url.pathname.startsWith('/api/') ||
		url.pathname.startsWith('/auth/') ||
		url.pathname.startsWith('/authorize') ||
		url.pathname.startsWith('/token') ||
		url.pathname.startsWith('/mcp') ||
		url.pathname.startsWith('/.well-known/')
	) {
		return;
	}

	if (url.pathname.startsWith('/_app/immutable/')) {
		event.respondWith(
			caches.match(req).then(
				(hit) =>
					hit ||
					fetch(req).then((res) => {
						if (res.ok) {
							const copy = res.clone();
							caches.open(CACHE_NAME).then((c) => c.put(req, copy));
						}
						return res;
					})
			)
		);
		return;
	}

	// Network-first for navigation / shell files so updates arrive promptly
	event.respondWith(
		fetch(req)
			.then((res) => {
				if (res.ok && req.mode === 'navigate') {
					const copy = res.clone();
					caches.open(CACHE_NAME).then((c) => c.put('/', copy));
				}
				return res;
			})
			.catch(() => caches.match(req).then((hit) => hit || caches.match('/')))
	);
});
