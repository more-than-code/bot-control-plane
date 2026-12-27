import adapter from '@sveltejs/adapter-static';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';

/** @type {import('@sveltejs/kit').Config} */
const config = {
	preprocess: vitePreprocess(),
	kit: {
		// A static app served by the API (spec-console-embedded §4.3): every page is the fallback, rendered in the
		// browser (ssr = false in the root layout).
		adapter: adapter({ fallback: '200.html' }),
		// The page's own policy, with hashes of SvelteKit's inline scripts. The API adds base-uri, object-src and
		// frame-ancestors as a header (§12 A3).
		csp: {
			mode: 'hash',
			directives: {
				'default-src': ['self'],
				// Turnstile's box, which the sign-up and reset forms load only when a busy day asks for a person.
				'script-src': ['self', 'https://challenges.cloudflare.com'],
				'frame-src': ['https://challenges.cloudflare.com'],
				// Svelte and bits-ui set inline styles (transitions, positioning).
				'style-src': ['self', 'unsafe-inline'],
				// Google account avatars.
				'img-src': ['self', 'data:', 'https:'],
				'connect-src': ['self'],
				'base-uri': ['self'],
				'object-src': ['none']
			}
		},
		// A release build with SOURCE_DATE_EPOCH (the container image, docs/containers.md)
		// gets a fixed app version name, so the same tag builds the same files. Without it
		// SvelteKit uses the build time, as before.
		...(process.env.SOURCE_DATE_EPOCH ? { version: { name: process.env.SOURCE_DATE_EPOCH } } : {})
	}
};

export default config;
