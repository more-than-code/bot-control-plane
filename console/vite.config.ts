import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, searchForWorkspaceRoot } from 'vite';

export default defineConfig({
	plugins: [tailwindcss(), sveltekit()],
	server: {
		host: '0.0.0.0',
		port: 5180,
		strictPort: true,
		// The What's new page inlines the repository's CHANGELOG.md ($lib/changelog-entries); allow only that file outside console/.
		fs: { allow: [searchForWorkspaceRoot(process.cwd()), '../CHANGELOG.md'] }
	},
	preview: {
		host: '0.0.0.0',
		port: 5180,
		strictPort: true
	}
});
