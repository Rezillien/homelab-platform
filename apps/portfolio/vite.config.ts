import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

export default defineConfig({
	plugins: [
		sveltekit({
			compilerOptions: {
				// Runes everywhere except in libraries. Can go with Svelte 6.
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			// Fully static: the edge VM serves build/ as plain files.
			// 404.html is the shell nginx returns for unknown paths.
			adapter: adapter({ fallback: '404.html' }),
			// Prerendered pages get a CSP <meta> with hashes of their inline scripts.
			// frame-ancestors can't go in a <meta>; the edge sends it as a header.
			csp: {
				mode: 'hash',
				directives: {
					'default-src': ['self'],
					'script-src': ['self'],
					'style-src': ['self', 'unsafe-inline'],
					'img-src': ['self', 'data:'],
					// The Infinimap status check (src/lib/infinimap.ts).
					'connect-src': ['self', 'https://map.kazior.dev'],
					'object-src': ['none'],
					'base-uri': ['self'],
					'form-action': ['none']
				}
			}
		})
	]
});
