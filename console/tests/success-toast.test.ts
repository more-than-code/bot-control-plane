import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { afterEach, describe, test } from 'node:test';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import { toast } from 'svelte-sonner';
import RootLayout from '../src/routes/+layout.svelte';
import { Toaster } from '@more-than-code/product-kit-web/sonner';
import { toastHealthSaved, toastImageSaved, toastMemberAdded } from '../src/lib/success-toast.ts';
import { setPageUrl, setRouteId } from './stubs/app-state.ts';

const read = (path: string) => readFileSync(new URL(`../${path}`, import.meta.url), 'utf8');

describe('Toaster in the root layout', () => {
	const children = createRawSnippet(() => ({ render: () => '<p>child</p>' }));
	const data = { user: null, orgs: [], projects: [], theme: 'system' as const, timeZone: 'UTC', whatsNew: null };

	test('the app shell mounts one bottom-center Toaster with a polite live region', () => {
		setPageUrl('http://console.example/projects');
		setRouteId('/projects');
		const app = render(RootLayout, { props: { children, data } }).body;
		const sections = [...app.matchAll(/<section\b[^>]*>/g)].map((m) => m[0]);
		const region = sections.filter((tag) => tag.includes('aria-live'));
		assert.equal(region.length, 1, 'one toaster region');
		assert.match(region[0] ?? '', /aria-live="polite"/);
		assert.match(region[0] ?? '', /aria-label="Notifications alt\+T"/);
		// After the footer: outside <main>, so no section re-render drops it.
		assert.ok(app.indexOf('aria-live="polite"') > app.indexOf('</footer>'));
		const layout = read('src/routes/+layout.svelte');
		assert.equal(layout.match(/<Toaster\b/g)?.length, 1);
		assert.notEqual(layout.indexOf('<Toaster position="bottom-center" />'), -1);
	});
});

describe('success toasts', () => {
	const original = toast.success;
	let calls: unknown[][] = [];
	function record(): void {
		calls = [];
		toast.success = ((...args: unknown[]) => {
			calls.push(args);
			return 1;
		}) as typeof toast.success;
	}
	afterEach(() => {
		toast.success = original;
	});

	test('each success shows its exact text once', () => {
		record();
		toastImageSaved('aihub-edvisor');
		assert.deepEqual(calls, [['Saved aihub-edvisor.']]);
		record();
		toastHealthSaved();
		assert.deepEqual(calls, [['Saved health checks.']]);
		record();
		toastMemberAdded('ada@example.com');
		assert.deepEqual(calls, [['Added ada@example.com.']]);
	});

	test('the Add member toast waits until the dialog has finished closing', () => {
		const dialog = read('src/lib/components/FormDialog.svelte');
		assert.notEqual(dialog.indexOf('<Dialog.Root bind:open onOpenChangeComplete={closeComplete}>'), -1);
		assert.match(dialog, /function closeComplete\(isOpen: boolean\) \{\s*if \(!isOpen\) onCloseComplete\?\.\(\);/);
		const members = read('src/routes/projects/[id]/MembersSection.svelte');
		assert.notEqual(members.indexOf('onAdded={(email) => (pendingAdded = email)}'), -1);
		assert.notEqual(members.indexOf('onCloseComplete={onAddMemberClosed}'), -1);
		assert.match(
			members,
			/function onAddMemberClosed\(\) \{\s*const email = pendingAdded;\s*pendingAdded = null;\s*if \(email\) toastMemberAdded\(email\);/
		);
		const form = read('src/routes/projects/[id]/AddMemberForm.svelte');
		assert.equal(form.includes('onAdded(null)'), false);
		assert.notEqual(form.indexOf("if (result.type === 'redirect') onAdded(email);"), -1);
	});

	test('the callbacks that announce a save are wired to the toasts', () => {
		const page = read('src/routes/projects/[id]/+page.svelte');
		assert.notEqual(page.indexOf('onSaved={toastImageSaved}'), -1, 'create image dialog');
		assert.notEqual(page.indexOf('onImageSaved={toastImageSaved}'), -1, 'catalog section');
		assert.notEqual(page.indexOf('onHealthSaved={toastHealthSaved}'), -1, 'copy rows');
		const health = read('src/routes/projects/[id]/HealthChecks.svelte');
		assert.equal(health.includes('onSaved?.(null)'), false);
		assert.notEqual(health.indexOf('if (next.announce != null) onSaved?.(next.announce);'), -1);
		// The inline success lines are gone. Errors stay inline.
		for (const file of [
			'src/routes/projects/[id]/CatalogSection.svelte',
			'src/routes/projects/[id]/MembersSection.svelte'
		]) {
			const source = read(file);
			assert.equal(source.includes('kind="success"'), false, file);
			assert.equal(source.includes('<Notice kind="error">'), true, file);
		}
	});
});

describe('Toaster', () => {
	test('svelte-sonner stays the kit Toaster\'s pinned peer, without mode-watcher', () => {
		const pkg = JSON.parse(read('package.json')) as { devDependencies: Record<string, string> };
		assert.equal(pkg.devDependencies['svelte-sonner'], '1.2.1');
		assert.equal('mode-watcher' in pkg.devDependencies, false);
		// The server render still works (no document) and adds only the live region.
		const html = render(Toaster, { props: { position: 'bottom-center' } }).body;
		assert.match(html, /aria-live="polite"/);
	});
});
