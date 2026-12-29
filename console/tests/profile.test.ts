// The Profile page (docs/spec-profile-page.md, api-v1 v1.123). The card is the kit's and tested there; here is what the
// console passes it, and the person's own activity under it.
import assert from 'node:assert/strict';
import { after, afterEach, describe, test } from 'node:test';
import { render } from 'svelte/server';
import { ApiError } from '../src/lib/api.ts';
import { i18n } from '../src/lib/i18n.ts';
import { parseOwnActivity } from '../src/lib/shape.ts';
import { KINDS, ownDidText } from '../src/lib/user-activity.ts';
import { kindIcon } from '../src/lib/activity-icons.ts';
import OwnActivity from '../src/routes/account/profile/OwnActivity.svelte';
import ProfilePage from '../src/routes/account/profile/+page.svelte';
import { envelope, installFetch } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';
import { card } from './stubs/profile-card.ts';

const PROJECT = '00000000-0000-4000-8000-000000000003';
const savedFetch = globalThis.fetch;
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();
const show = (user: object = { name: 'Mira', email: 'mira@example.com', avatarUrl: '/v1/users/u/avatar?v=1' }) => {
	setPageUrl('http://console.example/account/profile');
	return render(ProfilePage as never, { props: { data: { user } } as never }).body;
};
const activity = (days: object[]) => render(OwnActivity as never, { props: { initial: parseOwnActivity({ days }) } as never }).body;
const DAY = {
	day: '2026-12-27',
	events: [
		{ kind: 'deploy', count: 3, via: ['mcp'], project: { id: PROJECT, name: 'shop' } },
		{ kind: 'host_approved', count: 1, via: ['console', 'mcp'] },
		{ kind: 'account_changed', count: 1, via: ['console'] },
		{ kind: 'weird-word', count: 2, via: ['weird-word'], project: { id: 'x', name: 'bad' } }
	]
};

describe('profile', { concurrency: false }, () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});
	afterEach(() => i18n.setLocale('en'));

	test('the card gets the person, and each save makes its call', async () => {
		assert.match(text(show()), /^Account menu .*Profile Profile Your activity/);
		const props = card.props!;
		assert.deepEqual([props.name, props.picture, props.email, props.methodsHref], ['Mira', '/v1/users/u/avatar?v=1', 'mira@example.com', '/account/sign-in']);
		const sent: Array<{ call: string; type: string | null; csrf: string | null; body: unknown }> = [];
		globalThis.fetch = (async (url: string, init: RequestInit) => {
			const headers = new Headers(init.headers);
			sent.push({ call: `${init.method} ${url}`, type: headers.get('content-type'), csrf: headers.get('x-deploybot-console'), body: init.body });
			return init.method === 'DELETE' ? new Response(null, { status: 204 }) : envelope({});
		}) as typeof fetch;
		const picture = new Blob(['jpeg'], { type: 'image/jpeg' });
		await props.onsavename('Mi');
		await props.onsavepicture(picture);
		await props.onremovepicture();
		assert.deepEqual(sent.map((one) => one.call), ['PUT /v1/me/profile', 'PUT /v1/me/avatar', 'DELETE /v1/me/avatar']);
		assert.ok(sent.every((one) => one.csrf));
		assert.equal(sent[0]!.body, '{"name":"Mi"}');
		// The picture is the body itself; the browser adds its type.
		assert.deepEqual([sent[1]!.body, sent[1]!.type], [picture, null]);
	});

	test('a refusal reaches the card with its code', async () => {
		show();
		installFetch(() => envelope(null, 413, 'picture_too_large', 'too large'));
		await assert.rejects(card.props!.onsavepicture(new Blob(['x'])), (err) => err instanceof ApiError && err.code === 'picture_too_large');
	});

	test('own activity: one line per kind and project, spoken to the person, in three languages', async () => {
		const html = activity([DAY]);
		assert.match(
			text(html),
			/Only you see this\. 27 Dec Deployed a service 3 times · shop · through an AI agent Approved a host · in the console and through an AI agent Changed your account · in the console Did 2 other things$/
		);
		assert.match(html, new RegExp(`href="/projects/${PROJECT}"[^>]*>shop</a>`));
		assert.doesNotMatch(html, /weird-word|their|bad/);
		await i18n.setLocale('zh-CN');
		assert.match(text(activity([DAY])), /你的动态 .*部署服务 3 次 · shop · 通过 AI agent .*更改账户 1 次 · 通过控制台/);
		await i18n.setLocale('zh-TW');
		assert.match(text(activity([DAY])), /你的動態 .*部署服務 3 次 · shop · 透過 AI agent .*變更帳號 1 次 · 透過主控台/);
	});

	test('a skeleton while it loads, one sentence for an empty month, and a week before Show all', () => {
		const loading = render(OwnActivity as never, { props: {} as never }).body;
		assert.match(loading, /aria-busy="true"/);
		assert.match(text(loading), /Loading your activity$/);
		assert.match(text(activity([])), /Nothing in the last 30 days\.$/);
		const days = Array.from({ length: 8 }, (_, n) => ({ ...DAY, day: `2026-12-${20 - n}` }));
		const eight = activity(days);
		assert.equal(eight.match(/<h3/g)?.length, 7);
		assert.match(text(eight), /Show all days$/);
		assert.doesNotMatch(activity(days.slice(1)), /Show all days/);
		assert.equal(parseOwnActivity({}), null);
	});

	test('every kind has an icon, and no sentence says "their" to the person', () => {
		for (const kind of KINDS) {
			assert.ok(kindIcon(kind), kind);
			// Refused actions are left out of a person's own activity.
			if (kind !== 'agent_refused') for (const count of [1, 4]) assert.doesNotMatch(ownDidText({ kind, count }), /\btheir (AI agent|account)/, kind);
		}
	});
});
