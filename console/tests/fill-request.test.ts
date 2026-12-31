import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, before, describe, test } from 'node:test';
import { isActionFailure, isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { FILL_TEXT as FILL_KEYS, fillBody, fillView, isValueRequestId, lineBreakCheck, parseFillRequest, withoutValue } from '../src/lib/fill-request.ts';
import { safeNext } from '../src/lib/safe-next.ts';
import { actions, load } from '../src/lib/fill-page.ts';
import FillPage from '../src/routes/fill/[id]/+page.svelte';
import { envelope, fakeEvent, inFull, installFetch, PROJECT, SHELL, TOKEN, USER } from './harness.ts';
import { said, UNEXPECTED } from './said.ts';

const FILL_TEXT = said(FILL_KEYS);

// api-v1 v1.28 items 4–6, spec-env-request-value §3.3 and AC 8.

const ID = 'AbCdEfGhIjKlMnOpQrStUvWxYz0123456789-_abcde';
const SECRET = 'typed-secret-value-0123456789';
const originalFetch = globalThis.fetch;

function page(overrides: Record<string, unknown> = {}): Record<string, unknown> {
	return {
		request_id: ID,
		project_id: PROJECT.id,
		project_name: 'Lab',
		set: 'services',
		key: 'STRIPE_API_KEY',
		state: 'pending',
		expires_at: '2026-11-15T10:15:00Z',
		created_at: '2026-11-15T10:00:00Z',
		reason: 'Needed for checkout',
		...overrides
	};
}

function fillEvent(input: { id?: string; user?: boolean; form?: Record<string, string>; headers?: Record<string, string> } = {}) {
	const id = input.id ?? ID;
	return fakeEvent({
		url: `http://console.example/fill/${id}`,
		session: input.user === false ? undefined : TOKEN,
		user: input.user === false ? null : USER,
		projects: [PROJECT],
		params: { id },
		form: input.form,
		requestHeaders: input.headers
	}).event;
}

function data<T>(value: T): Exclude<T, void | undefined | null> {
	if (value == null) assert.fail('missing data');
	return value as Exclude<T, void | undefined | null>;
}

function htmlOf(loaded: unknown, form: unknown = null): string {
	return render(FillPage, { props: { data: { ...SHELL, ...(loaded as object) }, form } as never }).body;
}

describe('value request fill page', () => {
	after(() => {
		globalThis.fetch = originalFetch;
	});

	test('the page says who gets the value, and links to it once it is saved (DD 8vxp)', () => {
		for (const [over, place, saved, view, href] of [
			[{}, 'Every catalog entry that uses this set gets it.', 'STRIPE_API_KEY is saved in the shared env set services.', 'View it in Settings', 'tab=settings&amp;env.set=services&amp;env.key=STRIPE_API_KEY&amp;env.do=view#env-sets'],
			[{ set: '@web', entry: 'web' }, 'No other entry gets it.', 'STRIPE_API_KEY is saved for the catalog entry web only.', 'View it in web', 'tab=catalog&amp;catalog.q=web&amp;catalog.key=STRIPE_API_KEY']
		] as const) {
			const pending = htmlOf({ view: 'form', request: parseFillRequest(page(over), ID), message: null });
			assert.ok(pending.includes(place));
			assert.equal(pending.includes('data-saved-link'), false);
			const filled = { view: 'used', request: parseFillRequest(page({ ...over, state: 'filled' }), ID), message: null };
			const after = htmlOf(filled, { saved: true, revealPending: false });
			assert.ok(after.includes(saved) && after.includes(view) && after.includes(href));
			// Opened again later, the used link still leads there; a declined one does not.
			assert.ok(htmlOf(filled).includes(href));
			assert.equal(htmlOf({ ...filled, request: parseFillRequest(page({ ...over, state: 'declined' }), ID) }).includes('data-saved-link'), false);
		}
	});

	// api-v1 v1.128 (DD eny8): a value that is not a secret.
	const plainEntry = { plain: true, set: '', entry: 'web', key: 'CLIENT_ID' };
	const pendingHtml = (over: Record<string, unknown>) => htmlOf({ view: 'form', request: parseFillRequest(page(over), ID), message: null });

	test('a plain request says that the value is not hidden and who can read it', () => {
		for (const [over, readers] of [
			[plainEntry, 'Everyone who can open the entry web can read it, and so can their AI apps.'],
			[{ plain: true, key: 'CLIENT_ID' }, 'Owners and admins of this project and its organization can read it in Settings.']
		] as const) {
			const html = pendingHtml(over);
			for (const text of ['Enter a plain value', 'a value that is not a secret', 'Plain value', 'This value will not be hidden.', readers, 'press Decline and ask the agent for a secret link', 'Save as plain']) {
				assert.ok(html.includes(text), text);
			}
			// Nothing a secret link promises: no encryption, no masking, no Generate.
			for (const text of ['stored encrypted', 'The agent never sees it', 'Show value', 'Generate', 'type="password"']) assert.equal(html.includes(text), false, text);
			assert.match(html.match(/<input[^>]*id="fill-value"[^>]*>/)?.[0] ?? '', /type="text"/);
		}
		const secret = pendingHtml({});
		assert.equal(secret.includes('data-plain-notice'), false);
		assert.ok(secret.includes('stored encrypted') && secret.includes('Generate'));
	});

	test('a plain replacement says so, and a plain save links to the entry', () => {
		const html = pendingHtml({ ...plainEntry, replace: true });
		for (const text of ['Replace the value of CLIENT_ID', 'replace a value that is not a secret', 'Replace value', "The old value can't be recovered."]) assert.ok(html.includes(text), text);
		const after = htmlOf({ view: 'used', request: parseFillRequest(page({ ...plainEntry, state: 'filled' }), ID), message: null }, { saved: true, revealPending: false });
		assert.ok(after.includes('CLIENT_ID is saved for the catalog entry web only.') && after.includes('catalog.q=web&amp;catalog.key=CLIENT_ID'));
	});

	test('a plain request fails closed on a place or a flag it cannot trust', () => {
		assert.equal(parseFillRequest(page(), ID)?.plain, false);
		assert.equal(parseFillRequest(page(plainEntry), ID)?.plain, true);
		for (const bad of [{ plain: 'true' }, { ...plainEntry, entry: '' }, { ...plainEntry, plain: false }, { ...plainEntry, set: '@web' }]) {
			assert.equal(parseFillRequest(page(bad), ID), null, JSON.stringify(bad));
		}
	});

	test('a plain save that the API refuses for now keeps the form and never echoes the value', async () => {
		for (const [response, text] of [
			[envelope(null, 400, 'bad_request', 'this looks like a secret, so it was not saved as plain; decline and ask the agent for a secret link'), FILL_TEXT.looksSecret],
			[envelope(null, 409, 'conflict', 'the entry changed; save again'), FILL_TEXT.entryChanged]
		] as const) {
			installFetch(() => response.clone());
			const result = await actions.save(fillEvent({ form: { source: 'value', plain: '1', value: SECRET } }) as never);
			assert.ok(isActionFailure(result));
			assert.deepEqual(result.data, { message: text });
			assert.ok(htmlOf({ view: 'form', request: parseFillRequest(page(plainEntry), ID), message: null }, result.data).includes('id="fill-value"'));
		}
		const calls = installFetch(() => assert.fail('an empty value is not sent'));
		const empty = await actions.save(fillEvent({ form: { source: 'value', plain: '1', value: '' } }) as never);
		assert.ok(isActionFailure(empty));
		assert.deepEqual(empty.data, { message: 'Enter a value.' });
		assert.equal(calls.length, 0);
	});

	test('ids, shapes and bodies fail closed', () => {
		assert.equal(ID.length, 43);
		assert.equal(isValueRequestId(ID), true);
		for (const bad of ['', 'short', `${ID}x`, `${ID.slice(0, 42)}/`, `${ID.slice(0, 42)}.`]) assert.equal(isValueRequestId(bad), false, bad);
		assert.equal(parseFillRequest(page(), ID)?.key, 'STRIPE_API_KEY');
		assert.equal(parseFillRequest(page({ request_id: 'other' }), ID), null);
		assert.equal(parseFillRequest(page({ state: 'done' }), ID), null);
		assert.equal(parseFillRequest(page({ key: 'lower' }), ID), null);
		assert.equal(parseFillRequest(page({ reason: 7 }), ID), null);
		assert.equal(parseFillRequest([], ID), null);
		assert.equal(fillView('pending'), 'form');
		assert.equal(fillView('filled'), 'used');
		assert.equal(fillView('declined'), 'used');
		assert.equal(fillView('expired'), 'expired');
		assert.deepEqual(fillBody('value', SECRET, ''), { ok: true, body: { value: SECRET } });
		assert.deepEqual(fillBody('value', '', ''), { ok: false, message: FILL_TEXT.noValue });
		assert.deepEqual(fillBody('generate', '', 'password'), { ok: true, body: { generate: { kind: 'password', length: 32 } } });
		assert.deepEqual(fillBody('generate', SECRET, 'hex'), { ok: true, body: { generate: { kind: 'hex' } } });
		assert.equal(fillBody('generate', '', 'nope').ok, false);
		assert.equal(withoutValue(`bad ${SECRET} here`, SECRET), 'bad [redacted] here');
	});

	// api-v1 v1.78 (DD 3qbu): a request for a generated value opens on Generate with the agent's kind.
	test('a generated value request opens on Generate', async () => {
		assert.equal(parseFillRequest(page(), ID)?.generate, null);
		assert.deepEqual(parseFillRequest(page({ generate: { kind: 'hex', length: null } }), ID)?.generate, { kind: 'hex' });
		assert.deepEqual(parseFillRequest(page({ generate: { kind: 'password', length: 24 } }), ID)?.generate, { kind: 'password', length: 24 });
		for (const bad of [{ kind: 'uuid' }, { kind: 'hex', length: 20 }, { kind: 'password', length: 8 }, 'hex', [], null]) {
			assert.equal(parseFillRequest(page({ generate: bad }), ID)?.generate, null, JSON.stringify(bad));
		}
		assert.deepEqual(fillBody('generate', '', 'password', '24'), { ok: true, body: { generate: { kind: 'password', length: 24 } } });
		assert.deepEqual(fillBody('generate', '', 'password', '99'), { ok: true, body: { generate: { kind: 'password', length: 32 } } });

		installFetch(() => envelope(page({ generate: { kind: 'base64url', length: null } })));
		const html = htmlOf(data(await load(fillEvent() as never)));
		assert.match(html, new RegExp(FILL_TEXT.generateAsked.replace('.', '\\.')));
		assert.match(html, /data-generate-kind[^>]*>Base64url, 43 characters</);
		assert.match(html, /Other kinds/);
		assert.match(html, /<input[^>]*name="kind"[^>]*value="base64url"|<input[^>]*value="base64url"[^>]*name="kind"/);
		assert.equal(/id="fill-value"/.test(html), false);

		installFetch(() => envelope(page()));
		const typed = htmlOf(data(await load(fillEvent() as never)));
		assert.match(typed, /id="fill-value"/);
		assert.equal(typed.includes('Other kinds'), false);
	});

	test('signed out goes to sign-in and back to the same page', async () => {
		const calls = installFetch(() => assert.fail('no API call when signed out'));
		await assert.rejects(
			async () => {
				await load(fillEvent({ user: false }) as never);
			},
			(err: unknown) => isRedirect(err) && err.status === 303 && err.location === `/signin?next=${encodeURIComponent(`/fill/${ID}`)}`
		);
		assert.equal(safeNext(`/fill/${ID}`), `/fill/${ID}`);
		assert.equal(calls.length, 0);
	});

	test('a pending request shows its facts, the note as text, and a write-only field', async () => {
		const reason = '<a href="https://evil.test">click</a> <script>x</script>';
		const calls = installFetch((call) => {
			assert.equal(call.method, 'GET');
			assert.equal(call.url.pathname, `/v1/value-requests/${ID}/fill`);
			assert.equal(call.authorization, null);
			return envelope(page({ reason }));
		});
		const loaded = data(await load(fillEvent() as never));
		assert.equal(loaded.view, 'form');
		assert.equal(calls.length, 1);
		const html = inFull(() => htmlOf(loaded));
		assert.match(html, /Enter a value/);
		assert.match(html, /Lab/);
		assert.match(html, /services/);
		assert.match(html, /STRIPE_API_KEY/);
		assert.match(html, /What the agent says it is for/);
		// The reason is escaped text: no link, no script.
		assert.equal(html.includes('<a href="https://evil.test"'), false);
		assert.equal(html.includes('<script>x'), false);
		assert.match(html, /&lt;a href="https:\/\/evil.test">click&lt;\/a>/);
		const input = html.match(/<input[^>]*id="fill-value"[^>]*>/)?.[0] ?? '';
		assert.match(input, /type="password"/);
		assert.match(input, /autocomplete="new-password"/);
		assert.match(input, /name="value"/);
		assert.match(html, /New value for STRIPE_API_KEY/);
		const toggle = html.match(/<button[^>]*aria-label="Show value"[^>]*>/)?.[0] ?? '';
		assert.match(toggle, /aria-pressed="false"/);
		assert.equal(html.includes('aria-label="Hide value"'), false);
		assert.match(html, />Save</);
		assert.match(html, />Decline</);
		// Decline submits its own empty form: a typed value is never posted to ?/decline.
		assert.equal(html.includes('formaction'), false);
		assert.match(html, /<button[^>]*form="fill-decline"[^>]*>/);
		const declineForm = html.match(/<form[^>]*id="fill-decline"[^>]*>([\s\S]*?)<\/form>/);
		assert.ok(declineForm, 'decline form');
		assert.match(declineForm[0], /action="\?\/decline"/);
		assert.equal(declineForm[1].includes('<input'), false);
		assert.match(html, /Generate/);
	});

	test('used, expired, other user and a bad link show a message and no form', async () => {
		const cases: Array<[Response, string]> = [
			[envelope(page({ state: 'filled' })), FILL_TEXT.used],
			[envelope(page({ state: 'declined' })), FILL_TEXT.used],
			[envelope(page({ state: 'withdrawn' })), FILL_TEXT.withdrawn],
			[envelope(page({ state: 'expired' })), FILL_TEXT.expired],
			[envelope(null, 404, 'not_found', 'not found'), FILL_TEXT.missing]
		];
		for (const [response, text] of cases) {
			installFetch(() => response.clone());
			const loaded = data(await load(fillEvent() as never));
			const html = htmlOf(loaded);
			assert.equal(html.includes('<form'), false, text);
			assert.match(html, new RegExp(text.slice(0, 30).replace(/[.?]/g, '\\$&')), text);
		}
		const calls = installFetch(() => assert.fail('no API call for a bad id'));
		const bad = data(await load(fillEvent({ id: 'not-an-id' }) as never));
		assert.equal(bad.view, 'invalid');
		assert.equal(htmlOf(bad).includes('<form'), false);
		assert.equal(calls.length, 0);
	});

	test('save posts the value once and never returns it', async () => {
		const calls = installFetch((call) => {
			assert.equal(call.method, 'POST');
			assert.equal(call.url.pathname, `/v1/value-requests/${ID}/fill`);
			return envelope({ state: 'filled' });
		});
		const result = await actions.save(fillEvent({ form: { source: 'value', value: SECRET, kind: 'password' } }) as never);
		assert.deepEqual(JSON.parse(calls[0].body ?? ''), { value: SECRET });
		assert.deepEqual(result, { saved: true, revealPending: false });
		assert.equal(JSON.stringify(result).includes(SECRET), false);
		// use:enhance reloads the page data: the request is now filled, and only the saved notice shows.
		installFetch(() => envelope(page({ state: 'filled' })));
		const html = htmlOf(data(await load(fillEvent() as never)), result);
		assert.match(html, /STRIPE_API_KEY is saved in the shared env set services\. You can close this tab\./);
		assert.equal(html.includes('already used'), false);
		assert.equal(html.includes('<form'), false);
	});

	test('save failures keep the API text and never echo the value', async () => {
		const cases: Array<[Response, string]> = [
			[envelope(null, 409, 'conflict', 'this request was already used'), 'this request was already used'],
			[envelope(null, 409, 'conflict', 'this request has expired; ask the agent for a new one'), 'this request has expired; ask the agent for a new one'],
			[envelope(null, 404, 'not_found', 'not found'), FILL_TEXT.missing],
			[envelope(null, 400, 'bad_request', `bad ${SECRET}`), 'bad [redacted]']
		];
		for (const [response, text] of cases) {
			installFetch(() => response.clone());
			const result = await actions.save(fillEvent({ form: { source: 'value', value: SECRET } }) as never);
			assert.ok(isActionFailure(result));
			assert.equal((result.data as unknown as { message: string }).message, text);
			assert.equal(JSON.stringify(result).includes(SECRET), false);
		}
		const calls = installFetch(() => assert.fail('an empty value is not sent'));
		const empty = await actions.save(fillEvent({ form: { source: 'value', value: '' } }) as never);
		assert.ok(isActionFailure(empty));
		assert.equal(calls.length, 0);
	});

	test('a value with a line break is stopped with the file-request hint, and a one-line value is unchanged (api-v1 v1.39)', async () => {
		assert.equal(
			FILL_TEXT.lineBreak,
			'This value has line breaks, which env values cannot hold. For a key file such as a PEM, ask the agent to use a file request (request_file) instead.'
		);
		for (const value of ['-----BEGIN KEY-----\nabc\n-----END KEY-----', 'a\rb', 'a\r\nb', 'trailing\n']) {
			assert.equal(lineBreakCheck(value).block, true);
			assert.deepEqual(fillBody('value', value, ''), { ok: false, message: FILL_TEXT.lineBreak });
			const calls = installFetch(() => assert.fail('a value with a line break is not sent'));
			const result = await actions.save(fillEvent({ form: { source: 'value', value } }) as never);
			assert.ok(isActionFailure(result));
			assert.equal((result.data as unknown as { message: string }).message, FILL_TEXT.lineBreak);
			assert.equal(calls.length, 0);
		}
		assert.equal(lineBreakCheck('one line with spaces\t and tabs').block, false);
		assert.deepEqual(fillBody('value', 'one line', ''), { ok: true, body: { value: 'one line' } });
		// Generate ignores the value field.
		assert.equal(fillBody('generate', 'a\nb', 'hex').ok, true);
	});

	test('the line-break check blocks \\n, \\r\\n and a lone \\r, and lets empty and one-line text through (paste and drop)', async () => {
		for (const text of ['\n', 'a\nb', 'a\r\nb', 'a\rb', '\r']) assert.deepEqual(lineBreakCheck(text), { block: true }, JSON.stringify(text));
		for (const text of ['', 'one line', undefined, null]) assert.deepEqual(lineBreakCheck(text), { block: false }, JSON.stringify(text));
		// The hint is short; the file-request advice is only in the error.
		assert.equal(FILL_TEXT.lineBreakHint, 'One line only.');
		assert.match(FILL_TEXT.lineBreak, /request_file/);
		// The form shows the short hint, and no error or aria-invalid before any paste or drop.
		installFetch(() => envelope(page({})));
		const html = htmlOf(data(await load(fillEvent() as never)));
		assert.ok(html.includes(`id="fill-value-hint" class="text-muted-foreground text-sm">${FILL_TEXT.lineBreakHint}</p>`));
		assert.equal(html.includes('fill-value-error'), false);
		const input = html.slice(html.indexOf('id="fill-value"'), html.indexOf('>', html.indexOf('id="fill-value"')));
		assert.match(input, /aria-describedby="fill-value-hint"/);
		assert.equal(input.includes('aria-invalid="'), false);
	});

	test('generate fills, then the show-once dialog reveals through this page only', async () => {
		const calls = installFetch((call) => {
			if (call.url.pathname.endsWith('/fill') && call.method === 'POST') return envelope({ state: 'filled', reveal_pending: true });
			if (call.method === 'GET') return envelope(page({ state: 'filled' }));
			assert.equal(call.url.pathname, `/v1/projects/${PROJECT.id}/env-sets/services/keys/STRIPE_API_KEY/reveal`);
			return envelope({ key: 'STRIPE_API_KEY', value: 'generated-value' });
		});
		const saved = await actions.save(fillEvent({ form: { source: 'generate', kind: 'hex' } }) as never);
		assert.deepEqual(saved, { saved: true, revealPending: true });
		assert.deepEqual(JSON.parse(calls[0].body ?? ''), { generate: { kind: 'hex' } });

		// A form post without JavaScript is refused before the API.
		const before = calls.length;
		const plain = await actions.reveal(fillEvent({ form: { key: 'STRIPE_API_KEY' } }) as never);
		assert.ok(isActionFailure(plain));
		assert.equal(calls.length, before);

		const headers = { 'x-sveltekit-action': 'true', accept: 'application/json' };
		const shown = await actions.reveal(fillEvent({ form: { key: 'STRIPE_API_KEY' }, headers }) as never);
		assert.deepEqual(shown, { revealed: { key: 'STRIPE_API_KEY', value: 'generated-value' } });
		// The key must be the request's own key.
		const other = await actions.reveal(fillEvent({ form: { key: 'OTHER' }, headers }) as never);
		assert.ok(isActionFailure(other));
	});

	test('in a protected project the dialog hears that the passkey is needed (DD zj0l)', async () => {
		installFetch((call) =>
			call.method === 'GET' ? envelope(page({ state: 'filled' })) : envelope(null, 403, 'step_up_required', 'confirm with your passkey to change a protected project')
		);
		const headers = { 'x-sveltekit-action': 'true', accept: 'application/json' };
		const result = await actions.reveal(fillEvent({ form: { key: 'STRIPE_API_KEY' }, headers }) as never);
		assert.ok(isActionFailure(result));
		assert.equal((result.data as unknown as { revealCode: string }).revealCode, 'step_up_required');
	});

	test('decline posts and shows the declined notice', async () => {
		const calls = installFetch((call) => {
			if (call.method === 'GET') return envelope(page({ state: 'declined' }));
			assert.equal(call.url.pathname, `/v1/value-requests/${ID}/decline`);
			return envelope({ state: 'declined' });
		});
		const result = await actions.decline(fillEvent({ form: {} }) as never);
		assert.deepEqual(result, { declined: true });
		const html = htmlOf(data(await load(fillEvent() as never)), result);
		assert.match(html, /Declined\./);
		assert.equal(html.includes('already used'), false);
		assert.equal(html.includes('<form'), false);
		assert.equal(calls.filter((call) => call.method === 'POST').length, 1);
	});

	test('a save or decline the API refused for good hides the form and shows only the message', async () => {
		installFetch(() => envelope(null, 409, 'conflict', 'this request has expired; ask the agent for a new one'));
		const refused = await actions.save(fillEvent({ form: { source: 'value', value: SECRET } }) as never);
		assert.ok(isActionFailure(refused));
		assert.equal((refused.data as unknown as { closed: boolean }).closed, true);
		installFetch(() => envelope(null, 404, 'not_found', 'not found'));
		const gone = await actions.decline(fillEvent({ form: {} }) as never);
		assert.ok(isActionFailure(gone));
		assert.equal((gone.data as unknown as { closed: boolean }).closed, true);
		// A bad value keeps the form for another try.
		installFetch(() => envelope(null, 400, 'bad_request', 'value is too long'));
		const retry = await actions.save(fillEvent({ form: { source: 'value', value: SECRET } }) as never);
		assert.ok(isActionFailure(retry));
		assert.equal((retry.data as unknown as { closed: boolean }).closed, false);

		installFetch(() => envelope(page()));
		const loaded = data(await load(fillEvent() as never));
		const html = htmlOf(loaded, { message: 'this request has expired; ask the agent for a new one', closed: true });
		assert.match(html, /this request has expired; ask the agent for a new one/);
		assert.equal(html.includes('<form'), false);
		assert.equal(html.includes('What the agent says it is for'), false);
		assert.match(html, /id="fill-result"[^>]*tabindex="-1"/);
	});

	test('a load failure shows only its message', async () => {
		installFetch(() => envelope(null, 503, 'unavailable', 'API unavailable'));
		const loaded = data(await load(fillEvent() as never));
		assert.equal(loaded.view, 'error');
		const html = htmlOf(loaded);
		assert.equal(html.includes('<form'), false);
		assert.equal(html.includes(FILL_TEXT.missing.slice(0, 30)), false);
		assert.ok(loaded.message && html.includes(loaded.message.slice(0, 20)), 'message shown');
		installFetch(() => envelope({ unexpected: true }));
		const odd = data(await load(fillEvent() as never));
		assert.equal(odd.view, 'error');
		assert.equal(odd.message, UNEXPECTED);
	});

	test('the Generate branch posts the kind', () => {
		const source = readFileSync(new URL('../src/routes/fill/[id]/+page.svelte', import.meta.url), 'utf8');
		const branch = source.slice(source.indexOf("{#if source === 'generate'}"), source.indexOf('{:else}', source.indexOf("{#if source === 'generate'}")));
		assert.match(branch, /<Input type="hidden" name="kind" value=\{kind\} \/>/);
		assert.match(source, /<Input type="hidden" name="source" value=\{source\} \/>/);
	});

	test('the page uses enhance and reuses the reveal dialog', () => {
		const source = readFileSync(new URL('../src/routes/fill/[id]/+page.svelte', import.meta.url), 'utf8');
		assert.match(source, /use:enhance/);
		assert.match(source, /EnvRevealDialog/);
		assert.equal(source.includes('{@html'), false);
	});

	// api-v1 v1.147 (DD 1r1b): several values on one link.
	const PAIR = [
		{ key: 'S3_ACCESS_KEY_ID', plain: true, generate: null, replace: false },
		{ key: 'S3_SECRET_ACCESS_KEY', plain: false, generate: null, replace: false }
	];
	const pair = (over: Record<string, unknown> = {}) => page({ key: '', set: 'r2', values: PAIR, ...over });
	const pairForm = (id: string, secret: string) => ({
		'source.S3_ACCESS_KEY_ID': 'value', 'plain.S3_ACCESS_KEY_ID': '1', 'value.S3_ACCESS_KEY_ID': id,
		'source.S3_SECRET_ACCESS_KEY': 'value', 'value.S3_SECRET_ACCESS_KEY': secret
	});
	/** The posted form: `key` once for each value, in order. */
	function pairEvent(fields: Record<string, string>) {
		const event = fillEvent({ form: fields }) as { request: Request };
		const form = new FormData();
		for (const { key } of PAIR) form.append('key', key);
		for (const [name, value] of Object.entries(fields)) form.set(name, value);
		event.request = new Request('http://console.example/', { method: 'POST', body: form });
		return event as never;
	}
	const pairHtml = (over: Record<string, unknown> = {}, form: unknown = null) => htmlOf({ view: 'form', request: parseFillRequest(pair(over), ID), message: null }, form);

	test('several values: one block for each, with its kind, its field and who can read a plain one', () => {
		const html = pairHtml();
		for (const text of ['Enter 2 values', 'asked for these env values', '1 secret value, 1 plain value', '2 new values', 'Every catalog entry that uses this set gets them.', 'Save 2 values', 'Owners and admins of this project and its organization can read it in Settings.']) {
			assert.ok(html.includes(text), text);
		}
		const [plain, secret] = html.split('data-fill-value=').slice(1);
		assert.ok(plain.includes('Plain, not hidden') && plain.includes('data-plain-notice') && !plain.includes('Generate'));
		assert.match(plain.match(/<input[^>]*id="fill-S3_ACCESS_KEY_ID"[^>]*>/)?.[0] ?? '', /type="text"/);
		assert.ok(secret.includes('Secret, stored encrypted') && secret.includes('Generate') && !secret.includes('data-plain-notice'));
		assert.match(secret.match(/<input[^>]*id="fill-S3_SECRET_ACCESS_KEY"[^>]*>/)?.[0] ?? '', /type="password"/);
		assert.equal((html.match(/ required/g) ?? []).length >= 2, true);
		// A stored value and an asked-for generated one say so in their own block only.
		const other = pairHtml({ values: [{ ...PAIR[0], replace: true }, { ...PAIR[1], generate: { kind: 'hex' } }] }).split('data-fill-value=').slice(1);
		assert.ok(other[0].includes('data-replace-note') && !other[1].includes('data-replace-note'));
		assert.ok(other[1].includes('data-generate-asked') && other[1].includes('name="kind.S3_SECRET_ACCESS_KEY"') && !other[1].includes('id="fill-S3_SECRET_ACCESS_KEY"'));
	});

	test('a long key name wraps in the label of its field, so a phone page does not grow sideways (DD klb2)', () => {
		const html = htmlOf({ view: 'form', request: parseFillRequest(page({ key: 'A'.repeat(64) }), ID), message: null });
		assert.match(html.match(/<label[^>]*for="fill-value"[^>]*>/)?.[0] ?? '', /wrap-anywhere/);
	});

	test('several values fail closed, and one listed value is the page of today', () => {
		assert.equal(parseFillRequest(pair(), ID)?.values.length, 2);
		assert.equal(parseFillRequest(pair({ set: '', entry: 'web' }), ID)?.entry, 'web');
		const one = parseFillRequest(page({ values: [{ key: 'STRIPE_API_KEY', plain: false, generate: null, replace: false }] }), ID);
		assert.deepEqual(one?.values.map((value) => value.key), ['STRIPE_API_KEY']);
		assert.ok(htmlOf({ view: 'form', request: one, message: null }).includes('Enter a value'));
		for (const bad of [{ values: 'x' }, { values: [] }, { values: [PAIR[0], PAIR[0]] }, { values: [PAIR[0], { ...PAIR[1], plain: 'no' }] }, { values: [PAIR[0], { ...PAIR[1], key: 'a b' }] }, { key: 'S3_ACCESS_KEY_ID' }, { set: '' }, { set: '@web', entry: 'web' }]) {
			assert.equal(parseFillRequest(pair(bad), ID), null, JSON.stringify(bad));
		}
	});

	test('several values are saved with one call, then named with one link', async () => {
		const calls = installFetch(() => envelope({ state: 'filled', reveal_pending: ['S3_SECRET_ACCESS_KEY', 'OTHER'] }));
		const result = await actions.save(pairEvent({ ...pairForm('id-123', ''), 'source.S3_SECRET_ACCESS_KEY': 'generate', 'kind.S3_SECRET_ACCESS_KEY': 'hex' }));
		assert.deepEqual(result, { saved: true, revealKeys: ['S3_SECRET_ACCESS_KEY'] });
		assert.equal(calls.length, 1);
		assert.deepEqual(JSON.parse(calls[0].body ?? ''), { values: [{ key: 'S3_ACCESS_KEY_ID', value: 'id-123' }, { key: 'S3_SECRET_ACCESS_KEY', generate: { kind: 'hex' } }] });
		const html = htmlOf({ view: 'used', request: parseFillRequest(pair({ state: 'filled' }), ID), message: null }, { saved: true, revealKeys: [] });
		for (const text of ['2 values are saved in the shared env set r2: S3_ACCESS_KEY_ID and S3_SECRET_ACCESS_KEY.', 'View them in Settings', 'env.set=r2&amp;env.key=S3_ACCESS_KEY_ID']) assert.ok(html.includes(text), text);
		assert.equal((html.match(/data-saved-link/g) ?? []).length, 1);
	});

	test('a refusal of one of several values shows at its field and never holds a typed value', async () => {
		const refused = (key: string, msg: string, status = 400, code = 'bad_request') => envelope({ key }, status, code, msg);
		const both = { S3_ACCESS_KEY_ID: 'The marked fields hold the same text, and one of them is not hidden. Check which value belongs where.', S3_SECRET_ACCESS_KEY: '' };
		for (const [answer, form, want] of [
			[refused('S3_ACCESS_KEY_ID', 'S3_ACCESS_KEY_ID: this looks like a secret, so it was not saved as plain; decline and ask the agent for a secret link'), pairForm(SECRET, 'b'), { message: 'Nothing was saved. Check what is marked below.', fields: { S3_ACCESS_KEY_ID: FILL_TEXT.looksSecret } }],
			[refused('S3_ACCESS_KEY_ID', 'S3_ACCESS_KEY_ID and S3_SECRET_ACCESS_KEY hold the same text, and S3_ACCESS_KEY_ID is not hidden; check which value belongs where'), pairForm(SECRET, SECRET), { message: 'Nothing was saved. Check what is marked below.', fields: both }],
			[refused('S3_ACCESS_KEY_ID', 'S3_ACCESS_KEY_ID and S3_SECRET_ACCESS_KEY hold the same text, and S3_ACCESS_KEY_ID is not hidden; check which value belongs where'), pairForm(`id-123:${SECRET} `, SECRET), { message: 'Nothing was saved. Check what is marked below.', fields: both }],
			[refused('S3_SECRET_ACCESS_KEY', `S3_SECRET_ACCESS_KEY: bad ${SECRET}`), pairForm(SECRET.slice(6, 12), SECRET), { message: 'Nothing was saved. Check what is marked below.', fields: { S3_SECRET_ACCESS_KEY: 'bad [redacted]' } }],
			[envelope(null, 409, 'conflict', 'the entry changed; save again'), pairForm('id-123', SECRET), { message: FILL_TEXT.entryChanged }],
			[refused('S3_ACCESS_KEY_ID', 'S3_ACCESS_KEY_ID is a secret; ask for it without plain', 409, 'conflict'), pairForm('id-123', SECRET), { message: 'S3_ACCESS_KEY_ID is a secret; ask for it without plain', closed: true }]
		] as const) {
			installFetch(() => answer.clone());
			const result = await actions.save(pairEvent(form));
			assert.ok(isActionFailure(result));
			assert.deepEqual(result.data, want);
			const html = pairHtml({}, result.data);
			const marked = 'fields' in want ? Object.keys(want.fields) : [];
			for (const { key } of PAIR) {
				const input = html.match(new RegExp(`<input[^>]*id="fill-${key}"[^>]*>`))?.[0];
				if (!('closed' in want)) assert.equal(/aria-invalid="true"/.test(input ?? ''), marked.includes(key), `${key} ${want.message}`);
				else assert.equal(input, undefined);
			}
		}
		const calls = installFetch(() => assert.fail('an incomplete form is not sent'));
		const empty = await actions.save(pairEvent(pairForm('', 'a\nb')));
		assert.ok(isActionFailure(empty));
		assert.deepEqual(empty.data, { message: 'Nothing was saved. Check what is marked below.', fields: { S3_ACCESS_KEY_ID: 'Enter a value.', S3_SECRET_ACCESS_KEY: FILL_TEXT.lineBreak } });
		assert.equal(calls.length, 0);
	});

	test('a generated one of several values is shown by its key, for an entry from its private set', async () => {
		for (const [over, path] of [[{}, '/env-sets/r2/keys/S3_SECRET_ACCESS_KEY/reveal'], [{ set: '', entry: 'web' }, '/catalog/web/']] as const) {
			const calls = installFetch(({ url }) => (url.pathname.endsWith('/fill') ? envelope(pair({ ...over, state: 'filled' })) : envelope({ key: 'S3_SECRET_ACCESS_KEY', value: 'made' })));
			const headers = { accept: 'application/json', 'x-sveltekit-action': 'true' };
			const shown = await actions.reveal(fillEvent({ form: { key: 'S3_SECRET_ACCESS_KEY' }, headers }) as never);
			assert.deepEqual(shown, { revealed: { key: 'S3_SECRET_ACCESS_KEY', value: 'made' } });
			assert.ok(String(calls.at(-1)?.url).includes(path), String(calls.at(-1)?.url));
			assert.ok(isActionFailure(await actions.reveal(fillEvent({ form: { key: 'OTHER' }, headers }) as never)));
		}
	});
});
