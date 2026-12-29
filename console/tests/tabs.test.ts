import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { render } from 'svelte/server';
import Tabs from '../src/lib/components/Tabs.svelte';

// The project strip and the org strip's Projects tab.
const items = [
	{ key: 'projects', label: 'Projects', href: '/orgs/home?tab=projects' },
	{ key: 'hosts', label: 'Hosts', href: '/projects/lab?tab=hosts' },
	{ key: 'catalog', label: 'Catalog & services', href: '/projects/lab?tab=catalog' },
	{ key: 'members', label: 'Members', href: '/projects/lab?tab=members' },
	{ key: 'settings', label: 'Settings', href: '/projects/lab?tab=settings' }
];

test('each project section tab shows an icon after its label', () => {
	const html = render(Tabs, { props: { items, current: 'catalog', label: 'Project sections' } }).body;
	const icons = [
		['Projects', 'lucide-folder-kanban'],
		['Hosts', 'lucide-server'],
		['Catalog &amp; services', 'lucide-library'],
		['Members', 'lucide-users'],
		['Settings', 'lucide-settings']
	] as const;
	for (const [label, icon] of icons) {
		const at = html.indexOf(`>${label}`);
		assert.ok(at >= 0, label);
		const link = html.slice(html.lastIndexOf('<a', at), html.indexOf('</a>', at));
		assert.equal(link.includes(icon), true, `${label} icon`);
		assert.equal(link.indexOf(label) < link.indexOf(icon), true, `${label} icon follows the label`);
	}
});

test('every tab of the organization, project and host pages has an icon', () => {
	const pages = { 'lib/org-tabs.ts': ['projects', 'ssh', 'settings'], 'routes/projects/[id]/+page.svelte': ['catalog', 'databases'], 'routes/hosts/[id]/+page.svelte': ['overview', 'services', 'policy', 'ssh'] };
	for (const [route, expected] of Object.entries(pages)) {
		const source = readFileSync(new URL(`../src/${route}`, import.meta.url), 'utf8');
		const keys = [...source.matchAll(/key: '([a-z-]+)'(?: as const)?, label: [^{}]*?, href: /g)].map((match) => match[1]);
		for (const key of expected) assert.ok(keys.includes(key), `${route} ${key} is read`);
		for (const key of keys) {
			const html = render(Tabs, { props: { items: [{ key, label: key, href: '#' }], current: '', label: 'x' } }).body;
			assert.match(html, /<svg/, `${route} ${key} icon`);
		}
	}
});
