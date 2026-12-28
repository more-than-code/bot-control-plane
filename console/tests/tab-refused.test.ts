import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { refusedTabNote } from '../src/lib/tab-refused.ts';

// DD i3pt: a link to an admin-only tab says whose tab it is when the role cannot use it.

test('a refused admin-only tab gets a note; a shown or unknown tab does not', () => {
	assert.equal(
		refusedTabNote('host', 'policy', 'overview', 'pi3'),
		'This link opens the Policy tab of pi3, which only owners and admins of the organization can use. Send them the link.'
	);
	assert.equal(refusedTabNote('host', 'policy', 'policy', 'pi3'), null);
	assert.match(refusedTabNote('host', 'services', 'overview', 'pi3') ?? '', /Services tab of pi3, which only owners and admins of the organization and members of a project with deploy access/);
	assert.match(refusedTabNote('host', 'check', 'overview', 'pi3') ?? '', /Check tab of pi3, which only owners and admins of the organization/);
	assert.equal(refusedTabNote('host', null, 'overview', 'pi3'), null);
	assert.equal(refusedTabNote('host', 'processes', 'overview', 'pi3'), null);
	assert.match(refusedTabNote('project', 'settings', 'hosts', 'web') ?? '', /Settings tab of web, which only admins of the project/);
	assert.equal(refusedTabNote('project', 'settings', 'settings', 'web'), null);
	assert.match(refusedTabNote('org', 'hosts', 'projects', 'Acme') ?? '', /Hosts tab of Acme, which only its owners and admins/);
	assert.match(refusedTabNote('org', 'tokens', 'projects', 'Acme') ?? '', /Hosts tab of Acme/);
	assert.equal(refusedTabNote('org', 'tokens', 'hosts', 'Acme'), null, 'the old tokens tab opens Hosts for an admin');
	assert.match(refusedTabNote('org', 'settings', 'projects', 'Acme') ?? '', /Settings tab of Acme/);
	assert.equal(refusedTabNote('org', 'members', 'members', 'Acme'), null);
});

test('the host, project and org pages show the note under their tabs', () => {
	for (const path of ['../src/routes/hosts/[id]/+page.svelte', '../src/routes/projects/[id]/+page.svelte', '../src/routes/orgs/[id]/+page.svelte']) {
		const source = readFileSync(new URL(path, import.meta.url), 'utf8');
		assert.match(source, /refusedTabNote\('(host|project|org)', page\.url\.searchParams\.get\('tab'\)/, path);
		assert.match(source, /<Tabs [^>]*\/>\n(?:\t\{#if viewing\}\n.*\n)?\t\{(?:#|:else )if refusedNote\}\n\t\t<div [^>]*data-refused-tab><Notice tone="info">\{refusedNote\}<\/Notice><\/div>/, path);
	}
});
