import assert from 'node:assert/strict';
import { test } from 'node:test';
import { render } from 'svelte/server';
import ConfirmForm from '../src/lib/components/ConfirmForm.svelte';
import SettingsSection from '../src/routes/projects/[id]/SettingsSection.svelte';
import { confirmSubmitDisabled, typeToConfirmMatches } from '../src/lib/confirm.ts';
import { readFileSync } from 'node:fs';
import { PROJECT } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

function decode(value: string): string {
	return value.replaceAll('&amp;', '&').replaceAll('&quot;', '"').replaceAll('&#39;', "'");
}

function inputTags(html: string): string[] {
	return [...html.matchAll(/<input\b[^>]*>/g)].map((match) => match[0]);
}

function buttonTags(html: string): string[] {
	return [...html.matchAll(/<button\b[^>]*>/g)].map((match) => match[0]);
}

function attr(tag: string, name: string): string | null {
	const found = tag.match(new RegExp(`(?:^|\\s)${name}="([^"]*)"`));
	return found ? decode(found[1] ?? '') : null;
}

const hidden = [{ name: 'host_id', value: '00000000-0000-4000-8000-0000000000aa' }];

test('the confirm dialog posts the hidden fields', () => {
	setPageUrl('http://console.example/projects/1?tab=hosts&hosts.q=pi');
	const action = '?tab=hosts&hosts.q=pi&/revokeCredential';
	const body = decode(
		render(ConfirmForm, {
			props: {
				id: 'revoke-host-1',
				action,
				hidden
			}
		}).body
	);
	assert.equal(body.includes('confirm='), false);
	// The kit's Confirm draws the buttons; the form in it holds none.
	assert.deepEqual(buttonTags(body), []);
	const form = body.match(/<form\b[^>]*>/);
	assert.ok(form);
	assert.equal(attr(form[0], 'method'), 'POST');
	assert.equal(attr(form[0], 'action'), action);
	const fields = inputTags(body);
	assert.equal(fields.length, 1);
	assert.equal(attr(fields[0] ?? '', 'type'), 'hidden');
	assert.equal(attr(fields[0] ?? '', 'name'), 'host_id');
	assert.equal(attr(fields[0] ?? '', 'value'), hidden[0]?.value);
});

test('the confirm dialog posts repeated hidden names, such as a host policy with two images and two projects', () => {
	setPageUrl('http://console.example/hosts/1?tab=policy');
	const policy = [
		{ name: 'base_hash', value: 'abc' },
		{ name: 'edge', value: '1' },
		{ name: 'image', value: 'ghcr.io/acme/*' },
		{ name: 'image', value: 'docker.io/library/nginx' },
		{ name: 'project', value: 'lab' },
		{ name: 'project', value: 'shop' }
	];
	const body = decode(
		render(ConfirmForm, {
			props: { id: 'apply-policy', action: '?tab=policy&/applyPolicy', hidden: policy }
		}).body
	);
	assert.deepEqual(
		inputTags(body).map((tag) => ({ name: attr(tag, 'name'), value: attr(tag, 'value') })),
		policy
	);
	// Svelte's client each block throws on a repeated key; server render does not check, so pin the key here.
	const source = readFileSync(new URL('../src/lib/components/ConfirmForm.svelte', import.meta.url), 'utf8');
	assert.equal(/\{#each hidden as field \(field\.name\)\}/.test(source), false);
});

test('type-to-confirm stays disabled until the text matches', () => {
	assert.equal(typeToConfirmMatches('', 'Lab'), false);
	assert.equal(typeToConfirmMatches('Lab', 'Lab'), true);
	assert.equal(typeToConfirmMatches('lab', 'Lab'), false);
	const cases = [
		{ typed: '', disabled: true },
		{ typed: 'nope', disabled: true },
		{ typed: 'lab', disabled: true },
		{ typed: 'Lab', disabled: false }
	] as const;
	for (const item of cases) {
		assert.equal(confirmSubmitDisabled(item.typed, 'Lab'), item.disabled);
		assert.equal(confirmSubmitDisabled(item.typed, null), false);
		setPageUrl('http://console.example/projects/1?tab=settings');
		const body = decode(
			render(ConfirmForm, {
				props: {
					id: 'delete-project',
					action: '?tab=settings&/deleteProject',
					typeToConfirm: { name: 'confirm', expected: 'Lab', label: 'Type Lab to confirm' },
					typed: item.typed
				}
			}).body
		);
		const confirm = inputTags(body).find((tag) => attr(tag, 'name') === 'confirm');
		assert.ok(confirm);
		assert.equal(attr(confirm, 'value'), item.typed);
		assert.equal(confirm.includes('value="Lab"') && item.typed !== 'Lab', false);
		assert.equal(body.includes('type="hidden"'), false);
	}
	// The confirm button's rule, and the same rule for Enter in the field (the form has no button to block it).
	const action = readFileSync(new URL('../src/lib/components/ConfirmAction.svelte', import.meta.url), 'utf8');
	assert.match(action, /confirmDisabled=\{submitting \|\| passkeyBlocks \|\| confirmSubmitDisabled\(typed, typeToConfirm\?\.expected \?\? null\)\}/);
	const form = readFileSync(new URL('../src/lib/components/ConfirmForm.svelte', import.meta.url), 'utf8');
	assert.match(form, /if \(submitting \|\| confirmSubmitDisabled\(typed, typeToConfirm\?\.expected \?\? null\)\) return cancel\(\);/);
});

test('deleting a project or an organization runs the passkey check before its post (api-v1 v1.96)', () => {
	const form = readFileSync(new URL('../src/lib/components/ConfirmForm.svelte', import.meta.url), 'utf8');
	assert.match(form, /if \(guard && !\(await guard\(\)\)\) return cancel\(\);\s*submitting = true;/);
	const action = readFileSync(new URL('../src/lib/components/ConfirmAction.svelte', import.meta.url), 'utf8');
	assert.match(action, /guard=\{passkeyNeeds == null \? null : passkeyGuard\}/);
	// A dialog closed while the browser prompt was open posts nothing.
	assert.match(action, /return \(await current\.pass\(\)\) && open && step === current;/);
	// Skipped only once the account's passkeys were read and there are none, never while loading or after a failed read.
	assert.match(action, /passkeySkipped = \$derived\(passkeyIfSet && step\?\.passkeys === 0\);/);
	for (const [file, id, needs] of [
		['projects/[id]/SettingsSection.svelte', 'delete-project', 'psettings_delete_passkey'],
		['orgs/[id]/OrgSettingsSection.svelte', 'delete-org', 'oset_delete_passkey'],
		['projects/[id]/MembersSection.svelte', 'transfer-project', 'member_transfer_passkey'],
		['orgs/[id]/OrgMembersSection.svelte', 'transfer-org', 'member_transfer_passkey']
	] as const) {
		const source = readFileSync(new URL(`../src/routes/${file}`, import.meta.url), 'utf8');
		const block = [...source.matchAll(/<ConfirmAction\b[^]*?\n\t+\/>/g)].map((match) => match[0]).find((text) => text.includes(`id="${id}"`)) ?? '';
		assert.ok(block.includes(`passkeyNeeds={t('${needs}')}`), id);
		assert.match(block, /\scloseOnFailure\s/, id);
		// Deleting asks only someone who has a passkey (api-v1 v1.122); a handover asks everyone.
		assert.equal(/\spasskeyIfSet\s/.test(block), id.startsWith('delete-'), id);
	}
});

test('settings delete does not submit the project name', () => {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=settings`);
	const page = decode(
		render(SettingsSection, {
			props: { project: PROJECT, canOwner: true, message: null }
		}).body
	);
	assert.equal(
		inputTags(page).some((tag) => attr(tag, 'type') === 'hidden' && attr(tag, 'value') === PROJECT.name),
		false
	);
	assert.deepEqual(
		inputTags(page)
			.filter((tag) => attr(tag, 'value') === PROJECT.name)
			.map((tag) => attr(tag, 'name')),
		['name']
	);

	const body = decode(
		render(ConfirmForm, {
			props: {
				id: 'delete-project',
				action: '?tab=settings&/deleteProject',
				typeToConfirm: { name: 'confirm', expected: PROJECT.name, label: `Type ${PROJECT.name} to confirm` }
			}
		}).body
	);
	const inputs = inputTags(body);
	const confirm = inputs.find((tag) => attr(tag, 'name') === 'confirm');
	assert.ok(confirm);
	assert.equal(attr(confirm, 'value'), '');
	assert.equal(
		inputs.some((tag) => attr(tag, 'type') === 'hidden' && attr(tag, 'value') === PROJECT.name),
		false
	);
});

test('Make secret confirms with the default button; Delete, Remove and Revoke stay destructive', () => {
	// Every caller says its style and icon: a label is a translated text, so nothing is read from its words.
	const action = readFileSync(new URL('../src/lib/components/ConfirmAction.svelte', import.meta.url), 'utf8');
	assert.match(action, /\n\t\ticon: Component;/);
	assert.match(action, /\n\t\tdestructive: boolean;/);
	// The kit's Confirm draws the button in that style.
	assert.match(action, /import \{ Confirm \} from '@more-than-code\/product-kit-web\/confirm';/);
	assert.match(action, /<Confirm\s[^]*?\n\t\{destructive\}\n/);
	// The Make secret row action's label is the same on every row; key Delete names the key.
	const table = readFileSync(new URL('../src/routes/projects/[id]/EnvSetTable.svelte', import.meta.url), 'utf8');
	const makeSecret = table.match(/<ConfirmAction\s+id=\{domId\('make-secret', item\.key\)\}[^]*?\/>/)?.[0] ?? '';
	assert.match(makeSecret, /\slabel=\{t\('envset_make_secret'\)\}\s/);
	assert.match(makeSecret, /\sdestructive=\{false\}\s/);
	const keyDelete = table.match(/<ConfirmAction\s+id=\{domId\('delete', item\.key\)\}[^]*?\/>/)?.[0] ?? '';
	assert.match(keyDelete, /\slabel=\{t\('envset_delete_key', \{ key: item\.key \}\)\}\s/);
	assert.match(keyDelete, /\sdestructive\s/);
});

test('the confirm button is off while its post runs and can say so (DD 6201)', () => {
	const source = readFileSync(new URL('../src/lib/components/ConfirmForm.svelte', import.meta.url), 'utf8');
	assert.match(source, /submitting = true;\s*onSubmitting\?\.\(true\)/);
	assert.match(source, /finally \{\s*submitting = false;/);
	const action = readFileSync(new URL('../src/lib/components/ConfirmAction.svelte', import.meta.url), 'utf8');
	assert.match(action, /confirmDisabled=\{submitting \|\| passkeyBlocks \|\| confirmSubmitDisabled\(/);
	// `busy` would also lock Cancel and Escape, and a policy apply waits up to 80 s behind the dialog.
	assert.doesNotMatch(action, /\tbusy[=\n]/);
	assert.match(action, /confirmLabel=\{submitting && pendingLabel \? pendingLabel : confirmLabel\}/);
	const policy = readFileSync(new URL('../src/routes/hosts/[id]/PolicyTab.svelte', import.meta.url), 'utf8');
	assert.match(policy, /pendingLabel=\{t\('policy_applying'\)\}/);
	assert.match(policy, /disabled=\{empty \|\| running \|\| submitting \|\| !online\}/);
});
