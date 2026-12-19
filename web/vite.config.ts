import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

export default defineConfig({
	plugins: [sveltekit()],
	server: {
		proxy: {
			'/api': 'http://127.0.0.1:8000',
			'/auth': 'http://127.0.0.1:8000',
			'/authorize': 'http://127.0.0.1:8000',
			'/token': 'http://127.0.0.1:8000',
			'/mcp': 'http://127.0.0.1:8000',
			'/.well-known': 'http://127.0.0.1:8000'
		}
	}
});
