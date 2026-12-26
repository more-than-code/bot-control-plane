import { sveltekit } from '@sveltejs/kit/vite';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig } from 'vite';

// `pnpm dev` sends the demo's own routes to a local `deploybot-server demo`.
const proxy = { '/demo': process.env.DEMO_URL || 'http://127.0.0.1:8092' };

export default defineConfig({
	plugins: [tailwindcss(), sveltekit()],
	server: { host: '127.0.0.1', port: 5190, strictPort: true, proxy },
	preview: { host: '127.0.0.1', port: 5190, strictPort: true, proxy }
});
