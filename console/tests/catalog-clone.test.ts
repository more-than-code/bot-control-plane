import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { isActionFailure } from '@sveltejs/kit';
import type { CatalogEntry } from '../src/lib/api-types.ts';
import {
	cloneNameMessage,
	cloneOutcome,
	clonePortWarnings,
	cloneVolumes,
	defaultCloneName,
	opensEditFor,
	parseCloneAnswer
} from '../src/lib/catalog-clone.ts';
import { actions as projectActions } from '../src/lib/project-page.ts';
import { entryMenuItems } from '../src/lib/row-menu.ts';
import { imageCatalogEntry, programCatalogEntry } from './copies.ts';
import { envelope, fakeEvent, installFetch, PROJECT, TOKEN, USER } from './harness.ts';
import en from '../src/lib/i18n/en.ts';

function withVolumesAndPorts(): CatalogEntry {
	const entry = imageCatalogEntry('web');
	if (entry.kind !== 'image') throw new Error('image entry');
	entry.spec.volumes = [{ name: 'data', target: '/var/lib/data', read_only: false }];
	entry.spec.ports = [{ host: 8080, container: 80, public: false }];
	return entry;
}

function cloneEvent(form: Record<string, string>) {
	return fakeEvent({
		url: `http://console.example/projects/${PROJECT.id}?tab=catalog&/catalogClone`,
		session: TOKEN,
		user: USER,
		projects: [PROJECT],
		params: { id: PROJECT.id },
		form
	}).event as never;
}

describe('clone a catalog entry (api-v1 v1.66)', () => {
	test('the entry menu offers Clone to owners only, before Permissions and Delete', () => {
		const owner = entryMenuItems({ name: 'web', deploy: true, edit: true, owner: true }).map((item) => item.key);
		assert.deepEqual(owner, ['deploy', 'edit', 'clone', 'permissions', 'delete']);
		const clone = entryMenuItems({ name: 'web', deploy: true, edit: true, owner: true }).find((item) => item.key === 'clone');
		assert.equal(clone?.label, 'Clone web');
		assert.equal(clone?.phoneOnly, false);
		assert.equal(clone?.destructive ?? false, false);
		assert.equal(entryMenuItems({ name: 'web', deploy: true, edit: true, owner: false }).some((item) => item.key === 'clone'), false);
	});

	test('the default name is <name>-2, or the next free number, within 48 characters', () => {
		assert.equal(defaultCloneName('web', []), 'web-2');
		assert.equal(defaultCloneName('web', ['web', 'web-2', 'web-3']), 'web-4');
		const long = 'a'.repeat(47) + 'b';
		const name = defaultCloneName(long, []);
		assert.equal(name.length, 48);
		assert.ok(name.endsWith('-2'));
		// A cut that ends in a hyphen drops it.
		assert.equal(defaultCloneName('a'.repeat(45) + '-xyz', []), 'a'.repeat(45) + '-2');
	});

	test('the name check: format, image suffixes, taken names, volume length', () => {
		const image = withVolumesAndPorts();
		assert.equal(cloneNameMessage(image, 'web-2', ['web']), null);
		assert.match(cloneNameMessage(image, 'Web', []) ?? '', /lowercase/);
		assert.match(cloneNameMessage(image, 'web-old', []) ?? '', /-prev or -old/);
		assert.equal(cloneNameMessage(programCatalogEntry('cli'), 'cli-old', []), null);
		assert.equal(cloneNameMessage(image, 'web', ['web']), 'web already exists. Pick another name.');
		const longName = 'w'.repeat(44);
		assert.equal(
			cloneNameMessage(image, longName, []),
			`Volume data becomes ${longName}-data, longer than 48 characters. Pick a shorter name.`
		);
	});

	test('volumes are renamed and shared host ports are warned about', () => {
		const image = withVolumesAndPorts();
		assert.deepEqual(cloneVolumes(image, 'web-2'), [{ from: 'data', to: 'web-2-data' }]);
		assert.deepEqual(clonePortWarnings(image), ['Host port 8080 is also published by web. Change it before deploying both on one host.']);
		const program = programCatalogEntry('cli');
		assert.deepEqual(cloneVolumes(program, 'cli-2'), []);
		assert.deepEqual(clonePortWarnings(program), ['Port 3031 is also used by cli. Change it before running both on one host.']);
		assert.deepEqual(clonePortWarnings(imageCatalogEntry('api')), []);
	});

	test('the answer and the action data are read strictly', () => {
		assert.deepEqual(parseCloneAnswer({ name: 'web-2', warnings: ['w', 3] }), { name: 'web-2', warnings: ['w'] });
		assert.equal(parseCloneAnswer({ name: 'Bad Name' }), null);
		assert.equal(parseCloneAnswer(null), null);
		assert.deepEqual(cloneOutcome({ catalogClone: { result: { name: 'web-2', warnings: [] }, message: null } }), {
			result: { name: 'web-2', warnings: [] },
			message: null
		});
		assert.deepEqual(cloneOutcome({ catalogClone: { result: null, message: 'web-2 exists' } }), { result: null, message: 'web-2 exists' });
		assert.deepEqual(cloneOutcome(undefined), { result: null, message: en.clone_failed });
	});

	test('the action posts the new name to the clone route and returns the new entry', async () => {
		const calls = installFetch((call) => {
			assert.equal(call.method, 'POST');
			assert.equal(call.url.pathname, `/v1/projects/${PROJECT.id}/catalog/web/clone`);
			return envelope({ ...imageCatalogEntry('web-2'), cloned_from: 'web', warnings: ['host port 8080 is also published by web'] }, 201);
		});
		const done = await projectActions.catalogClone(cloneEvent({ source: 'web', name: ' web-2 ' }));
		assert.equal(isActionFailure(done), false);
		assert.equal(calls.length, 1);
		assert.equal(calls[0]?.body, JSON.stringify({ name: 'web-2' }));
		const data = done as { scope: string; catalogClone: { source: string; result: unknown; message: unknown } };
		assert.equal(data.scope, 'catalog');
		assert.deepEqual(data.catalogClone, { source: 'web', result: { name: 'web-2', warnings: ['host port 8080 is also published by web'] }, message: null });
	});

	test('the action refuses a bad name without calling the API, and passes the API message on', async () => {
		const skipped = installFetch(() => envelope(null, 500, 'error', 'should not run'));
		const bad = await projectActions.catalogClone(cloneEvent({ source: 'web', name: 'Not Valid' }));
		assert.equal(isActionFailure(bad), true);
		assert.equal(skipped.length, 0);

		installFetch(() => envelope(null, 409, 'conflict', 'name already exists'));
		const taken = await projectActions.catalogClone(cloneEvent({ source: 'web', name: 'api' }));
		assert.equal(isActionFailure(taken), true);
		const failure = taken as unknown as { status: number; data: { catalogClone: { message: string } } };
		assert.equal(failure.status, 409);
		assert.equal(failure.data.catalogClone.message, 'name already exists');

		installFetch(() => envelope({ unexpected: true }, 201));
		const odd = await projectActions.catalogClone(cloneEvent({ source: 'web', name: 'web-2' }));
		assert.equal((odd as unknown as { status: number }).status, 502);
	});

	test('the dialog uses the default name, the notes and the port warning', () => {
		// The dialog content is portalled, so server rendering shows none of it: check its source.
		const dialog = readFileSync(new URL('../src/routes/projects/[id]/CatalogCloneDialog.svelte', import.meta.url), 'utf8');
		assert.match(dialog, /defaultCloneName\(entry\.name, taken\)/);
		assert.match(dialog, /cloneNameMessage\(entry, trimmed, taken\)/);
		assert.match(dialog, /clonePortWarnings\(entry\)/);
		assert.match(dialog, /textParts\('clone_volumes'\)/);
		assert.match(dialog, /t\('clone_not_copied'\)/);
		assert.match(dialog, /name="source" value=\{entry\.name\}/);
	});

	test('a clone opens the new entry’s Edit dialog through the section', () => {
		const row = readFileSync(new URL('../src/routes/projects/[id]/CatalogEntryActions.svelte', import.meta.url), 'utf8');
		const section = readFileSync(new URL('../src/routes/projects/[id]/CatalogSection.svelte', import.meta.url), 'utf8');
		// The row starts from 0, so a row that mounts with a request (the reload that shows the clone) still opens Edit.
		assert.match(row, /let editSeen = 0;/);
		assert.match(row, /requests\.edit \+= 1/);
		assert.match(row, /if \(key === 'clone'\)/);
		assert.match(section, /editRequest=\{cloneEdit\.name === entry\.name \? cloneEdit\.request : 0\}/);
		assert.match(section, /toastCloned\(source, name\)/);
		// The row reports the request used and the section clears it.
		assert.match(row, /onEditRequestUsed\?\.\(\)/);
		assert.match(section, /onEditRequestUsed=\{cloneEditUsed\}/);
		assert.match(section, /cloneEdit = \{ name: '', request: cloneEdit\.request \}/);
	});

	test('Edit opens once per clone, and not again when the row mounts later', () => {
		// The new row mounts with the request set (the reload after the clone): it opens Edit.
		assert.equal(opensEditFor(1, 0), true);
		// The same request seen again: nothing.
		assert.equal(opensEditFor(1, 1), false);
		// Cleared by the section, then the row unmounts and mounts again (a filter hid and showed it): nothing.
		assert.equal(opensEditFor(0, 0), false);
		assert.equal(opensEditFor(0, 1), false);
		// A later clone into the same name opens it again.
		assert.equal(opensEditFor(2, 1), true);
	});
});
