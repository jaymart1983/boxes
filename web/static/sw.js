const CACHE_NAME = 'boxes-shell-v4';
const SHARE_CACHE = 'boxes-share-inbox';
const SHELL_URLS = ['/', '/manifest.webmanifest', '/logo.svg', '/icon-192.png', '/icons/icon-192.png'];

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
				Promise.all(
					keys
						.filter((k) => k !== CACHE_NAME && k !== SHARE_CACHE)
						.map((k) => caches.delete(k))
				)
			)
			.then(() => self.clients.claim())
	);
});

async function handleShareTarget(request) {
	try {
		const formData = await request.formData();
		const title = String(formData.get('title') || '').trim();
		const text = String(formData.get('text') || '').trim();
		const note = [title, text].filter(Boolean).join(' ').slice(0, 500);
		const files = formData
			.getAll('media')
			.filter((entry) => entry && typeof entry === 'object' && 'arrayBuffer' in entry && entry.size > 0);

		const cache = await caches.open(SHARE_CACHE);
		// Clear any stale entries before storing the new share batch
		const oldKeys = await cache.keys();
		await Promise.all(oldKeys.map((k) => cache.delete(k)));

		for (let i = 0; i < files.length; i++) {
			const file = files[i];
			const headers = new Headers();
			headers.set('Content-Type', file.type || 'application/octet-stream');
			headers.set('X-Share-Filename', encodeURIComponent(file.name || `shared-${i}`));
			await cache.put(`/__shared__/file-${i}`, new Response(file, { headers }));
		}
		await cache.put(
			'/__shared__/meta.json',
			new Response(JSON.stringify({ count: files.length, note }), {
				headers: { 'Content-Type': 'application/json' }
			})
		);
	} catch (_) {
		// Fall through to /inbox so the user still lands inside the app
	}
	return Response.redirect('/inbox?shared=1', 303);
}

self.addEventListener('fetch', (event) => {
	const req = event.request;
	const url = new URL(req.url);
	if (url.origin !== self.location.origin) return;

	// Intercept Android PWA Web Share Target POSTs and hand off files via CacheStorage
	// so the resulting GET /inbox?shared=1 carries SameSite=Lax session cookies cleanly.
	if (req.method === 'POST' && url.pathname === '/share-target') {
		event.respondWith(handleShareTarget(req));
		return;
	}

	if (req.method !== 'GET') return;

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
