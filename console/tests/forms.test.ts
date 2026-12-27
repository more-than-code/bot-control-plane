import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import type { SubmitFunction } from '@sveltejs/kit';
import { enhance } from '../src/lib/forms.ts';
import { envelope, installFetch, ORG, PROJECT } from './harness.ts';
import { page } from './stubs/app-state.ts';

// A double click on Create project made two projects with the same name.

type Button = { formAction: string; hasAttribute(name: string): boolean };

function button(...attributes: string[]): Button {
	return { formAction: '', hasAttribute: (name) => attributes.includes(name) };
}

/** A form with `enhance` on it. `press` sends the browser's submit event with that button. */
function newProjectForm(submit?: SubmitFunction) {
	let listener: (event: unknown) => Promise<void> = async () => {};
	const form = {
		action: 'http://console.example/projects?/create',
		addEventListener: (_type: string, fn: (event: unknown) => Promise<void>) => (listener = fn),
		removeEventListener: () => {}
	};
	enhance(form as unknown as HTMLFormElement, submit);
	return (submitter: Button | null) => {
		let prevented = false;
		const done = listener({ submitter, preventDefault: () => (prevented = true), stopImmediatePropagation: () => {} });
		return { done, prevented };
	};
}

/** Holds each POST until `release()`. */
function slowApi() {
	let release = () => {};
	const gate = new Promise<void>((resolve) => (release = resolve));
	const calls = installFetch(async () => {
		await gate;
		return envelope(PROJECT, 201);
	});
	return { calls, release };
}

const tick = () => new Promise((resolve) => setTimeout(resolve));

describe('enhance: one request per press', () => {
	const originals = { location: globalThis.location, FormData: globalThis.FormData };
	globalThis.location = new URL('http://console.example/projects') as unknown as Location;
	globalThis.FormData = class extends originals.FormData {
		constructor() {
			super();
			this.set('name', 'Lab');
			this.set('org_id', ORG.id);
		}
	};
	page.data = { orgs: [ORG] };
	const quiet: SubmitFunction = () => async () => {};

	test('a second press of the same button while its request runs sends nothing, and never leaves the page', async () => {
		const { calls, release } = slowApi();
		const press = newProjectForm(quiet);
		const create = button();
		const first = press(create);
		const second = press(create);
		await tick();
		assert.equal(calls.length, 1);
		assert.equal(second.prevented, true);
		release();
		await Promise.all([first.done, second.done]);
	});

	test('the button works again after the answer, after a cancel and after an error in the callback', async () => {
		const { calls, release } = slowApi();
		release();
		const create = button();
		const press = newProjectForm(quiet);
		await press(create).done;
		await press(create).done;
		assert.equal(calls.length, 2);

		let cancelled = 0;
		const cancels = newProjectForm(({ cancel }) => {
			cancelled += 1;
			cancel();
		});
		await cancels(create).done;
		await cancels(create).done;
		assert.equal(cancelled, 2);

		const throws = newProjectForm(() => async () => {
			throw new Error('callback');
		});
		await assert.rejects(throws(create).done, /callback/);
		await assert.rejects(throws(create).done, /callback/);
		assert.equal(calls.length, 4);
	});

	test('another button, a submit from code and a button marked data-overlap still send', async () => {
		const { calls, release } = slowApi();
		const press = newProjectForm(quiet);
		const preview = button('data-overlap');
		const sent = [press(button()), press(button()), press(null), press(null), press(preview), press(preview)];
		await tick();
		assert.equal(calls.length, 6);
		release();
		await Promise.all(sent.map((one) => one.done));
	});
});

test('source: New project disables Create while it runs; the catalog preview may overlap', () => {
	const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8');
	assert.match(read('../src/lib/components/NewProject.svelte'), /<Button type="submit" disabled=\{saving\}>\{t\('shell_create_project'\)\}<\/Button>/);
	assert.match(read('../src/routes/projects/[id]/CatalogEntryForm.svelte'), /<Button type="submit"[^>]* data-overlap [^>]*bind:ref=\{previewButton\}>/);
});
