import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { isActionFailure } from '@sveltejs/kit';
import { render } from 'svelte/server';
import type { EnvSet } from '../src/lib/api-types.ts';
import { envLinkNote, envRowActions, revealAnswer } from '../src/lib/env-generate.ts';
import { bellIcon, bellRows } from '../src/lib/bell-rows.ts';
import { parseNotification } from '../src/lib/notification-shape.ts';
import {
	base64urlToBytes,
	bytesToBase64url,
	checkCurrent,
	creationOptions,
	credentialJSON,
	eventText,
	parsePasskeyStatus,
	passkeyName,
	preparedFresh,
	promptFailedText,
	requestOptions
} from '../src/lib/passkey.ts';
import { parsePrivateKeys } from '../src/lib/private-keys.ts';
import { parseEnvSet } from '../src/lib/shape.ts';
import EnvSetTable from '../src/routes/projects/[id]/EnvSetTable.svelte';
import { actions as projectActions } from '../src/lib/project-page.ts';
import { envelope, fakeEvent, installFetch, PROJECT, TOKEN, USER } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

// Passkeys and showing a saved value again (api-v1 v1.81, spec-secret-reveal "Console").

const ID = '0f8f1c2e-6a7b-4c3d-9e1f-2a3b4c5d6e7f';

describe('base64url and the WebAuthn JSON forms', () => {
	test('base64url round-trips bytes, with and without padding', () => {
		const bytes = new Uint8Array([0, 1, 2, 250, 251, 252, 253, 254, 255]);
		const text = bytesToBase64url(bytes);
		assert.equal(text.includes('='), false);
		assert.equal(/[+/]/.test(text), false);
		assert.deepEqual([...base64urlToBytes(text)], [...bytes]);
		assert.deepEqual([...base64urlToBytes(`${text}==`)], [...bytes]);
	});

	test('creation options decode the challenge, user id and excluded credentials, and keep the rest', () => {
		const options = creationOptions({
			challenge: 'AQID',
			rp: { id: 'console.example.test', name: 'Deploybot' },
			user: { id: 'BAUG', name: 'a@example.com', displayName: 'A' },
			pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
			authenticatorSelection: {
				residentKey: 'preferred',
				userVerification: 'required'
			},
			attestation: 'none',
			timeout: 300000,
			excludeCredentials: [{ type: 'public-key', id: 'BwgJ', transports: ['internal'] }]
		});
		assert.deepEqual([...new Uint8Array(options.challenge as ArrayBuffer)], [1, 2, 3]);
		assert.deepEqual([...new Uint8Array(options.user.id as ArrayBuffer)], [4, 5, 6]);
		assert.equal(options.rp.id, 'console.example.test');
		assert.equal(options.authenticatorSelection?.userVerification, 'required');
		assert.equal(options.excludeCredentials?.length, 1);
		assert.deepEqual([...new Uint8Array(options.excludeCredentials?.[0]?.id as ArrayBuffer)], [7, 8, 9]);
		assert.throws(() => creationOptions({ challenge: 'AQID' }));
		assert.throws(() => creationOptions(null));
	});

	test('request options decode the challenge and allowed credentials', () => {
		const options = requestOptions({
			challenge: 'AQID',
			rpId: 'console.example.test',
			userVerification: 'required',
			allowCredentials: [{ type: 'public-key', id: 'BwgJ' }]
		});
		assert.deepEqual([...new Uint8Array(options.challenge as ArrayBuffer)], [1, 2, 3]);
		assert.equal(options.userVerification, 'required');
		assert.equal(options.allowCredentials?.length, 1);
		assert.throws(() => requestOptions({}));
	});

	test('a credential becomes the JSON the API reads', () => {
		const buf = (...values: number[]) => new Uint8Array(values).buffer;
		const created = credentialJSON({
			id: 'BwgJ',
			rawId: buf(7, 8, 9),
			type: 'public-key',
			authenticatorAttachment: 'platform',
			response: {
				clientDataJSON: buf(1),
				attestationObject: buf(2),
				getTransports: () => ['internal', 'hybrid']
			}
		});
		assert.deepEqual(created, {
			id: 'BwgJ',
			rawId: 'BwgJ',
			type: 'public-key',
			authenticatorAttachment: 'platform',
			clientExtensionResults: {},
			response: {
				clientDataJSON: 'AQ',
				attestationObject: 'Ag',
				transports: ['internal', 'hybrid']
			}
		});
		const asserted = credentialJSON({
			id: 'BwgJ',
			rawId: buf(7, 8, 9),
			type: 'public-key',
			response: {
				clientDataJSON: buf(1),
				authenticatorData: buf(3),
				signature: buf(4),
				userHandle: buf(5)
			}
		});
		assert.deepEqual(asserted.response, {
			clientDataJSON: 'AQ',
			authenticatorData: 'Aw',
			signature: 'BA',
			userHandle: 'BQ'
		});
	});

	test('a closed prompt asks to try again; a prepared ceremony is used for 4 minutes', () => {
		assert.match(promptFailedText(new DOMException('x', 'NotAllowedError')), /closed or timed out/);
		assert.match(promptFailedText(new DOMException('x', 'InvalidStateError')), /already has a passkey/);
		assert.match(promptFailedText(new Error('x')), /did not work/);
		assert.equal(preparedFresh(null), false);
		assert.equal(preparedFresh({ options: {}, at: 1_000 }, 1_000 + 3 * 60_000), true);
		assert.equal(preparedFresh({ options: {}, at: 1_000 }, 1_000 + 4 * 60_000), false);
	});
});

describe('the passkey list (GET /v1/me/passkeys)', () => {
	const payload = {
		passkeys: [
			{
				id: ID,
				name: 'Phone',
				created_at: '2026-12-17T01:00:00Z',
				last_used_at: null
			},
			{
				id: 'not-a-uuid',
				name: 'Bad',
				created_at: '2026-12-17T01:00:00Z',
				last_used_at: null
			}
		],
		events: [
			{
				at: '2026-12-17T02:00:00Z',
				action: 'passkey.check',
				name: 'Phone',
				ok: false
			},
			{
				at: '2026-12-17T01:00:00Z',
				action: 'passkey.add',
				name: 'Phone',
				ok: true
			},
			{
				at: '2026-12-17T01:00:00Z',
				action: 'env_set.key_reveal',
				name: '',
				ok: true
			}
		],
		checked_until: '2026-12-17T03:05:00Z',
		can_add: 'check',
		removal: {
			requested_at: '2026-12-17T02:00:00Z',
			effective_at: '2026-12-18T02:00:00Z'
		}
	};

	test('parses, leaving out a bad row and any action that is not a passkey one', () => {
		const status = parsePasskeyStatus(payload);
		assert.ok(status);
		assert.deepEqual(
			status.passkeys.map((row) => row.name),
			['Phone']
		);
		assert.deepEqual(status.events.map(eventText), ['Passkey check failed (Phone)', 'Passkey added (Phone)']);
		assert.equal(status.can_add, 'check');
		assert.equal(status.removal?.effective_at, '2026-12-18T02:00:00Z');
		assert.equal(checkCurrent(status, Date.parse('2026-12-17T03:04:00Z')), true);
		assert.equal(checkCurrent(status, Date.parse('2026-12-17T03:05:00Z')), false);
		assert.equal(parsePasskeyStatus({ ...payload, can_add: 'sign_in' }), null);
		assert.equal(parsePasskeyStatus({ ...payload, passkeys: null }), null);
		assert.equal(parsePasskeyStatus({ ...payload, removal: null })?.removal, null);
	});

	test('a name is trimmed, at most 40 characters, Passkey when empty', () => {
		assert.equal(passkeyName('  '), 'Passkey');
		assert.equal(passkeyName(' iPhone '), 'iPhone');
		assert.equal(passkeyName('x'.repeat(50)).length, 40);
	});
});

describe('Show value on env keys', () => {
	test('can_reveal parses on a secret only; missing is no Show value', () => {
		const set = parseEnvSet({
			name: 'app',
			updated_at: '2026-12-17T01:00:00Z',
			updated_by: USER.id,
			keys: [
				{
					key: 'API_TOKEN',
					is_secret: true,
					preview: 'su…',
					reveal_pending: false,
					needs_value: false,
					can_reveal: true
				},
				{
					key: 'OLD',
					is_secret: true,
					preview: null,
					reveal_pending: false,
					needs_value: false
				},
				{
					key: 'LOG_LEVEL',
					is_secret: false,
					value: 'debug',
					reveal_pending: false,
					needs_value: false,
					can_reveal: true
				}
			]
		});
		assert.ok(set);
		assert.deepEqual(
			set.keys.map((row) => envRowActions(row).showValue),
			[true, false, false]
		);
		const keys = parsePrivateKeys({
			private_keys: [
				{ key: 'TOKEN', is_secret: true, can_reveal: true },
				{ key: 'HOST', is_secret: false, can_reveal: true }
			]
		});
		assert.deepEqual(
			keys?.map((row) => [row.key, envRowActions(row).showValue]),
			[
				['HOST', false],
				['TOKEN', true]
			]
		);
	});

	test('pending keeps Reveal once; a placeholder offers nothing', () => {
		assert.deepEqual(
			envRowActions({
				is_secret: true,
				reveal_pending: true,
				can_reveal: true
			}),
			{ revealOnce: true, showValue: false, regenerate: false }
		);
		assert.equal(
			envRowActions({
				is_secret: true,
				reveal_pending: false,
				needs_value: true,
				can_reveal: true
			}).showValue,
			false
		);
	});

	test('the deep link points at Show value and never presses it', () => {
		const note = envLinkNote({ set: 'app', key: 'API_TOKEN', action: 'reveal' }, [
			{
				key: 'API_TOKEN',
				is_secret: true,
				reveal_pending: false,
				can_reveal: true
			}
		]);
		assert.equal(note.available, true);
		assert.match(note.text, /Show value/);
	});

	test('the table shows Show value on a key the API marks, not on others', () => {
		const set: EnvSet = {
			name: 'app',
			keys: [
				{
					key: 'API_TOKEN',
					is_secret: true,
					value: null,
					preview: 'su…',
					reveal_pending: false,
					needs_value: false,
					can_reveal: true
				},
				{
					key: 'OTHER',
					is_secret: true,
					value: null,
					preview: 'ot…',
					reveal_pending: false,
					needs_value: false
				}
			],
			updated_at: '2026-10-28T10:00:00Z',
			updated_by: USER.id
		};
		setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=settings`);
		const html = render(EnvSetTable, {
			props: {
				set,
				putAction: '?/putEnvKey',
				deleteAction: '?/deleteEnvKey',
				deleteSetAction: '?/deleteEnvSet',
				makeSecretAction: '?/makeEnvKeysSecret',
				mergeAction: '?/mergeEnvSet',
				revealAction: '?/revealEnvKey'
			}
		}).body;
		assert.match(html, /aria-label="Show value of API_TOKEN"/);
		assert.equal(html.includes('Show value of OTHER'), false);
	});

	test('step_up_required reaches the dialog as a code; other refusals stay a message', async () => {
		const url = `http://console.example/projects/${PROJECT.id}?tab=settings&/revealEnvKey`;
		const base = {
			session: TOKEN,
			user: USER,
			projects: [PROJECT],
			params: { id: PROJECT.id }
		};
		const headers = {
			'x-sveltekit-action': 'true',
			accept: 'application/json'
		};
		installFetch(() => envelope(null, 403, 'step_up_required', 'confirm with your passkey to show this value'));
		const failed = await projectActions.revealEnvKey(
			fakeEvent({
				...base,
				url,
				form: { set: 'app', key: 'API_TOKEN' },
				requestHeaders: headers
			}).event as never
		);
		assert.ok(isActionFailure(failed));
		assert.deepEqual(revealAnswer({ type: 'failure', data: failed.data }, 'API_TOKEN'), {
			ok: false,
			message: 'confirm with your passkey to show this value',
			code: 'step_up_required'
		});
		installFetch(() => envelope(null, 403, 'forbidden', 'only a project owner or admin can show a saved value'));
		const refused = await projectActions.revealEnvKey(
			fakeEvent({
				...base,
				url,
				form: { set: 'app', key: 'API_TOKEN' },
				requestHeaders: headers
			}).event as never
		);
		assert.ok(isActionFailure(refused));
		assert.deepEqual(revealAnswer({ type: 'failure', data: refused.data }, 'API_TOKEN'), {
			ok: false,
			message: 'only a project owner or admin can show a saved value'
		});
	});

	test('the dialog keeps the value in its own state only and masks it until Show', () => {
		const source = readFileSync(new URL('../src/routes/projects/[id]/EnvShowValueDialog.svelte', import.meta.url), 'utf8');
		assert.equal(/localStorage|sessionStorage|\btoast\(|goto\(|history\./.test(source), false);
		assert.match(source, /secretInput\(step\.status === 'shown' && !step\.visible/);
		assert.match(source, /SHOW_VALUE_MS/);
	});
});

describe('passkey notices in the bell', () => {
	const item = (kind: string, read = true) => ({
		key: `k-${kind}`,
		kind,
		title: 'A passkey was added to your account (Phone, 17 Dec 2026)',
		detail: 'If this was not you, remove it and sign out everywhere.',
		href: '/account/passkeys',
		at: '2026-12-17T01:00:00Z',
		read
	});

	test('the three kinds parse; a pending removal is never read and is urgent', () => {
		const added = parseNotification(item('passkey_added'));
		const pending = parseNotification(item('passkey_removal_pending', true));
		assert.equal(added?.kind, 'passkey_added');
		assert.equal(parseNotification(item('passkey_removed'))?.kind, 'passkey_removed');
		assert.equal(pending?.read, false);
		assert.ok(added && pending);
		const rows = bellRows([pending, added]);
		assert.deepEqual(
			rows.map((row) => [row.urgent, row.href]),
			[
				[true, '/account/passkeys'],
				[false, '/account/passkeys']
			]
		);
		assert.equal(bellIcon(added), bellIcon(pending));
		assert.equal(parseNotification(item('passkey_other')), null);
	});
});
