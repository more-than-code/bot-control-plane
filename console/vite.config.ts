import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, searchForWorkspaceRoot } from 'vite';

// `pnpm dev` and `pnpm preview` send the API's paths to a local API (spec-console-embedded §4.4), so the browser
// keeps one origin as it does when the API serves the console.
const api = process.env.BOT_API_URL || 'http://127.0.0.1:8090';
const proxy = { '/v1': api, '/auth/signin': api, '/auth/signout': api, '/auth/google/callback': api, '/auth/github/signin/callback': api };

export default defineConfig({
	plugins: [tailwindcss(), sveltekit()],
	server: {
		host: '0.0.0.0',
		port: 5180,
		strictPort: true,
		// The What's new page inlines the repository's CHANGELOG.md ($lib/changelog-entries); allow only that file outside console/.
		fs: { allow: [searchForWorkspaceRoot(process.cwd()), '../CHANGELOG.md'] },
		proxy
	},
	preview: {
		host: '0.0.0.0',
		port: 5180,
		strictPort: true,
		proxy
	}
});
