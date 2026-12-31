import assert from 'node:assert/strict';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { after, describe, test } from 'node:test';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { apiFetch, apiList } from '../src/lib/request-api.ts';
import { parseProject } from '../src/lib/shape.ts';
import { roleAtLeast, uiRole } from '../src/lib/roles.ts';
import { safeNext } from '../src/lib/safe-next.ts';
import { envelope, fakeEvent, installFetch, TOKEN, type FetchCall } from './harness.ts';

const originalFetch = globalThis.fetch;
const root = resolve(fileURLToPath(new URL('.', import.meta.url)), '..');

describe('auth session', { concurrency: false }, () => {
	after(() => {
		globalThis.fetch = originalFetch;
	});

	test('safeNext keeps a same-origin path and drops open redirects', () => {
		assert.equal(safeNext('/services?host=pi1'), '/services?host=pi1');
		assert.equal(safeNext('/foo/../../etc'), '/etc');
		assert.equal(safeNext('/@evil.com'), '/@evil.com');
		assert.equal(safeNext('//evil.com'), '/projects');
		assert.equal(safeNext('/\\evil.com'), '/projects');
		assert.equal(safeNext('/\\/evil.com'), '/projects');
		assert.equal(safeNext('/%2f%2fevil.com'), '/projects');
		assert.equal(safeNext('https://evil.com'), '/projects');
		assert.equal(safeNext('javascript:alert(1)'), '/projects');
		assert.equal(safeNext('/\t/evil'), '/projects');
		assert.equal(safeNext('/signin'), '/projects');
		assert.equal(safeNext('/signin?next=/'), '/projects');
		assert.equal(safeNext('/signout'), '/projects');
		assert.equal(safeNext('/auth/google/callback'), '/projects');
		assert.equal(safeNext(''), '/projects');
		assert.equal(safeNext(null), '/projects');
	});

	test('role helpers hide a control unless every source agrees', () => {
		assert.equal(roleAtLeast('owner', 'admin'), true);
		assert.equal(roleAtLeast('admin', 'admin'), true);
		assert.equal(roleAtLeast('viewer', 'admin'), false);
		assert.equal(roleAtLeast('admin', 'owner'), false);
		assert.equal(roleAtLeast(null, 'viewer'), false);
		assert.equal(uiRole('owner', 'viewer'), 'viewer');
		assert.equal(uiRole('viewer', 'owner'), 'viewer');
		assert.equal(uiRole('admin', 'admin'), 'admin');
		assert.equal(uiRole(null, 'owner'), 'owner');
		assert.equal(uiRole('owner', null), 'owner');
	});

	test('apiList counts items past the 500 row page cap', async () => {
		const page = Array.from({ length: 600 }, (_, index) => ({
			id: `00000000-0000-4000-8000-${index.toString(16).padStart(12, '0')}`,
			name: `p${index}`,
			slug: `p${index}`,
			role: 'viewer',
			created_at: '2026-10-13T00:00:00Z'
		}));
		installFetch((call: FetchCall) => {
			if (call.url.searchParams.get('cursor') === 'next-1') return envelope({ items: [], next_cursor: null });
			return envelope({ items: page, next_cursor: 'next-1' });
		});
		const { event } = fakeEvent({ url: 'http://pi.local/projects', session: TOKEN });
		const list = await apiList(event, '/v1/projects', parseProject);
		assert.equal(list.items.length, 500);
		assert.equal(list.omitted, 100);
		assert.equal(list.truncated, false);
	});

	test('apiFetch sends a timeout signal and does not follow redirects', async () => {
		const calls = installFetch(() => envelope({ items: [], next_cursor: null }));
		const { event } = fakeEvent({ url: 'http://pi.local/projects', session: TOKEN });
		await apiFetch(event, '/v1/projects');
		assert.equal(calls.length, 1);
		assert.ok(calls[0]?.signal instanceof AbortSignal);
		assert.equal(calls[0]?.signal?.aborted, false);
		assert.equal(calls[0]?.redirect, 'error');
	});

	test('apiList sets truncated when the page cap, item cap, or a repeated cursor stops the list', async () => {
		function project(index: number) {
			return {
				id: `00000000-0000-4000-8000-${index.toString(16).padStart(12, '0')}`,
				name: `p${index}`,
				slug: `p${index}`,
				role: 'viewer' as const,
				created_at: '2026-10-13T00:00:00Z'
			};
		}

		let pages = 0;
		installFetch(() => {
			pages += 1;
			return envelope({ items: [project(pages)], next_cursor: `c${pages}` });
		});
		const capped = await apiList(fakeEvent({ url: 'http://pi.local/projects', session: TOKEN }).event, '/v1/projects', parseProject);
		assert.equal(pages, 20);
		assert.equal(capped.items.length, 20);
		assert.equal(capped.truncated, true);

		pages = 0;
		installFetch(() => {
			pages += 1;
			return envelope({ items: [project(pages)], next_cursor: 'again' });
		});
		const repeated = await apiList(fakeEvent({ url: 'http://pi.local/projects', session: TOKEN }).event, '/v1/projects', parseProject);
		assert.equal(pages, 2);
		assert.equal(repeated.truncated, true);

		const batch = Array.from({ length: 500 }, (_, index) => project(index));
		pages = 0;
		installFetch(() => {
			pages += 1;
			return envelope({ items: batch, next_cursor: `more-${pages}` });
		});
		const full = await apiList(fakeEvent({ url: 'http://pi.local/projects', session: TOKEN }).event, '/v1/projects', parseProject);
		assert.equal(pages, 8);
		assert.equal(full.items.length, 4000);
		assert.equal(full.truncated, true);

		for (const file of [
			'src/routes/projects/+page.svelte',
			'src/routes/projects/[id]/HostsSection.svelte',
			'src/routes/projects/[id]/MembersSection.svelte'
		]) {
			const text = readFileSync(resolve(root, file), 'utf8');
			assert.equal(/More items not shown|t\('common_more_items'\)/.test(text), true, file);
			assert.equal(text.includes('truncated'), true, file);
		}
	});

	test('source does not store tokens in the browser', () => {
		const files: string[] = [];
		function walk(dir: string) {
			for (const name of readdirSync(dir)) {
				const path = resolve(dir, name);
				if (statSync(path).isDirectory()) walk(path);
				else files.push(path);
			}
		}
		walk(resolve(root, 'src'));
		for (const file of files) {
			if (!/\.(ts|js|svelte)$/.test(file)) continue;
			const text = readFileSync(file, 'utf8');
			// Only the drawer widths (whole pixels per drawer type, no token; spec-resizable-drawers) and the desktop
			// notifications switch (on or off; spec-console-live-updates §2.6) may use localStorage, and the relay's guide
			// for what was pasted into it (no secret, docs/spec-ssh-relay-setup.md).
			if (!file.endsWith(resolve(root, 'src/lib/drawer-width.ts')) && !file.endsWith(resolve(root, 'src/lib/desktop-notify.ts')) && !file.endsWith(resolve(root, 'src/lib/relay-guide.ts'))) {
				assert.equal(text.includes('localStorage'), false, file);
			}
			// Only the Catalog & services open-entry names (no token, spec §10) and the GitHub return target (a project and a
			// connect request id, spec-console-embedded §12 A2) may use sessionStorage, and one secret: the key of a terminal,
			// for the tab that asked for it alone (spec-ssh-terminal).
			const sessionOk = ['src/lib/catalog-open.ts', 'src/lib/github-return.ts', 'src/lib/terminal-key.ts'].some((ok) => file.endsWith(resolve(root, ok)));
			if (!sessionOk) assert.equal(text.includes('sessionStorage'), false, file);
			// No server code is left (spec-console-embedded §9 PR 7b); only the redaction helper names the session cookie.
			assert.equal(/\+(page|layout)\.server\.ts$|\+server\.ts$|hooks\.server\.ts$/.test(file), false, file);
			if (!file.endsWith(resolve(root, 'src/lib/redact.ts'))) {
				assert.equal(text.includes('bot_session'), false, file);
				assert.equal(text.includes('SESSION_COOKIE'), false, file);
			}
		}
	});
});
