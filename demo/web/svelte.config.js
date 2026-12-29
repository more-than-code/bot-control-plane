import adapter from '@sveltejs/adapter-static';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';

/** @type {import('@sveltejs/kit').Config} */
const config = {
	preprocess: vitePreprocess(),
	kit: {
		// A static page served by `deploybot-server demo` (demo/webui), rendered in the browser.
		adapter: adapter({ fallback: '200.html' }),
		// The page's own policy, with hashes of SvelteKit's inline scripts. The server adds base-uri, object-src and
		// frame-ancestors as a header.
		csp: {
			mode: 'hash',
			directives: {
				'default-src': ['self'],
				// Cloudflare's human check: its script, and the frame it opens.
				'script-src': ['self', 'https://challenges.cloudflare.com'],
				'frame-src': ['https://challenges.cloudflare.com'],
				'style-src': ['self', 'unsafe-inline'],
				'img-src': ['self', 'data:', 'https://deploybot.dev'],
				// The film, when no seat is free.
				'media-src': ['https://deploybot.dev'],
				// The visit counter of deploybot.dev (src/lib/count.ts): requests only, never its script.
				'connect-src': ['self', 'https://deploybot.goatcounter.com'],
				'base-uri': ['self'],
				'object-src': ['none']
			}
		},
		// A fixed version name makes the build reproducible, as in console/svelte.config.js.
		...(process.env.SOURCE_DATE_EPOCH ? { version: { name: process.env.SOURCE_DATE_EPOCH } } : {})
	}
};

export default config;
