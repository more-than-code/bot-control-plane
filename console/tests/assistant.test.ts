// The assistant (docs/spec-support-agent.md, step 2; api-v1 v1.116). The chat screen is the kit's, tested
// there; here is what the console sends, which answers it takes, and who sees it.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { after, afterEach, describe, test } from 'node:test';
import { Chat } from '@more-than-code/product-kit-web/chat';
import { createRawSnippet } from 'svelte';
import { isRedirect } from '@sveltejs/kit';
import { render } from 'svelte/server';
import { assistant } from '../src/lib/assistant.svelte.ts';
import { deleteChat, listChats, pageLink, proposedReport, readChat, turnOf } from '../src/lib/assistant-chats.ts';
import { startSession } from '../src/lib/assistant-session.ts';
import { ASSISTANT_LINKS, pageLinkText, problemSentence, starters, toolText } from '../src/lib/assistant-words.ts';
import { openHelp } from '../src/lib/help.ts';
import { i18n } from '../src/lib/i18n.ts';
import { parseMe } from '../src/lib/shape.ts';
import RootLayout from '../src/routes/+layout.svelte';
import ChatsPage from '../src/routes/account/chats/+page.svelte';
import { load as loadChats } from '../src/routes/account/chats/+page.ts';
import HelpPage from '../src/routes/account/help/+page.svelte';
import { envelope, installFetch, SHELL, USER } from './harness.ts';
import { setPageUrl, setRouteId } from './stubs/app-state.ts';

const CHAT = '00000000-0000-4000-8000-00000000000c';
const TURN = '00000000-0000-4000-8000-00000000000d';
const DATA = { ...SHELL, timeZone: 'UTC', whatsNew: null, reports: true };
const savedFetch = globalThis.fetch;
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();
const page = { href: 'http://console.example/hosts/x?tab=files', pathname: '/hosts/x', search: '?tab=files' };

function stream(...parts: object[]): Response {
	return new Response(parts.map((part) => `data: ${JSON.stringify(part)}\n\n`).join('') + 'data: [DONE]\n\n', { headers: { 'content-type': 'text/event-stream', 'x-vercel-ai-ui-message-stream': 'v1' } });
}
const until = async (done: () => boolean) => {
	for (let i = 0; i < 200 && !done(); i += 1) await new Promise((next) => setTimeout(next, 5));
	assert.ok(done(), 'timed out');
};

describe('the support agent', { concurrency: false }, () => {
	const savedLocation = globalThis.location;
	const savedFrame = globalThis.requestAnimationFrame;
	const savedCancel = globalThis.cancelAnimationFrame;
	Object.assign(globalThis, { location: page, requestAnimationFrame: (run: () => void) => setTimeout(run, 0), cancelAnimationFrame: (id: number) => clearTimeout(id) });
	after(() => {
		Object.assign(globalThis, { fetch: savedFetch, location: savedLocation, requestAnimationFrame: savedFrame, cancelAnimationFrame: savedCancel });
	});
	afterEach(async () => {
		assistant.forAccount(null);
		await i18n.setLocale('en');
	});

	test('the session says whether the server has an agent for this account', () => {
		const me = { user: USER, projects: [], orgs: [] };
		assert.equal(parseMe({ ...me, assistant: { available: true } })?.assistant, true);
		for (const value of [undefined, null, true, { available: 'yes' }]) assert.equal(parseMe({ ...me, assistant: value })?.assistant, false);
	});

	test('the assistant is in the header only where there is an agent, and not on a page that asks for one decision', () => {
		const show = (data: object, route = '/projects') => {
			setPageUrl('http://console.example' + route);
			setRouteId(route);
			return render(RootLayout as never, { props: { data: { ...DATA, ...data }, children: createRawSnippet(() => ({ render: () => '<p>page</p>' })) } as never }).body;
		};
		const button = /<button(?=[^>]*data-slot="assistant-button")(?=[^>]*title="Assistant")[^>]*aria-label="Assistant"[^>]*>([\s\S]*?)<\/button>/;
		const html = show({ assistant: true });
		assert.match(html.match(button)?.[1] ?? '', /<svg/);
		// Icons without a word, in this order; the account's name is its button's tooltip.
		const header = html.slice(html.indexOf('data-slot="assistant-button"'), html.indexOf('</header>'));
		assert.ok(header.indexOf('data-slot="notifications-bell"') < header.indexOf(`aria-label="Account: ${USER.name}"`));
		assert.match(header, new RegExp(`<button(?=[^>]*title="${USER.name}")[^>]*aria-label="Account: ${USER.name}"`));
		assert.equal(text(header.slice(header.indexOf('>') + 1).replace(/<span[^>]*data-slot="avatar[^>]*>[\s\S]*?<\/span>/g, '')).replaceAll(USER.name[0], '').trim(), '');
		assert.doesNotMatch(show({ assistant: false }), button);
		assert.doesNotMatch(show({}), button);
		assert.doesNotMatch(show({ assistant: true, user: null }), button);
		assert.doesNotMatch(show({ assistant: true }, '/setup/[id]'), button);
	});

	test('openHelp opens the panel where there is an agent, with nothing sent', async () => {
		const calls = installFetch(() => envelope(null));
		await openHelp({ topic: 'host' });
		assert.equal(assistant.open, false);
		assistant.forAccount(USER.id);
		await openHelp({ topic: 'host' });
		assert.equal(assistant.open, true);
		assert.match(assistant.chatId, /^[0-9a-f-]{36}$/);
		assert.equal(calls.length, 0);
		assert.deepEqual(starters('host')[0], "My host doesn't show up. What should I check?");
		assert.notDeepEqual(starters('host'), starters());
		assert.deepEqual(starters(undefined, false), starters('project'));
		assert.deepEqual(starters('host', false), starters('host'));
	});

	test('what it suggests follows the account, not a list the page itself has', async () => {
		assistant.forAccount(USER.id, false, false);
		assert.equal(assistant.hasProjects, false);
		assistant.forAccount(USER.id, false, true);
		assert.equal(assistant.hasProjects, true);
		// An organization's page has `projects` of its own, an object, which hides the layout's in `page.data`.
		// The panel draws nothing without a browser, so its source is read.
		const source = (path: string) => readFile(new URL(`../src/${path}`, import.meta.url), 'utf8');
		assert.match(await source('routes/+layout.svelte'), /assistant\.forAccount\(.*, \(data\.projects \?\? \[\]\)\.length > 0\)/);
		const panel = await source('lib/components/AssistantPanel.svelte');
		assert.ok(panel.includes('starters(assistant.topic, assistant.hasProjects)') && !panel.includes('page.data'));
	});

	test('another account, a new chat and a deleted chat leave nothing of the last one', async () => {
		installFetch(() => stream({ type: 'start', messageId: TURN }, { type: 'finish' }));
		assistant.forAccount(USER.id);
		await assistant.show();
		const first = assistant.chatId;
		const session = () => assistant.session;
		assistant.session!.send('mine');
		assistant.session!.draft = 'typed';
		assistant.reports.set('call', { id: TURN, status: 'sent' });
		await until(() => !assistant.session!.busy);
		assert.equal(assistant.changes > 0, true);
		await assistant.fresh();
		assert.notEqual(assistant.chatId, first);
		assert.deepEqual([assistant.session!.messages.length, assistant.session!.draft, assistant.reports.size], [0, 'typed', 0]);
		assistant.forget(first);
		assert.ok(assistant.session);
		assistant.forget(assistant.chatId);
		assert.equal(assistant.session, null);
		await assistant.show();
		session()!.draft = 'secret plan';
		assistant.forAccount('someone-else');
		assert.deepEqual([assistant.session, assistant.open, assistant.chatId], [null, false, '']);
		await assistant.show();
		assert.equal(session()!.draft, '');
	});

	test('an earlier chat comes back, and a report already sent from it is not offered again', async () => {
		const card = (id: string, turn: string) => ({ id: turn + '-assistant', role: 'assistant', parts: [{ type: 'tool-propose_report', toolCallId: id, state: 'output-available', input: {}, output: {} }] });
		const other = TURN.slice(0, -1) + 'e';
		installFetch((call) => call.url.pathname === '/v1/reports'
			? envelope({ items: [{ id: TURN, kind: 'defect', title: 'T', details: 'D', created_at: '2026-12-27T03:00:00Z' }], next_cursor: null })
			: envelope({ chat: {}, messages: [card('a', TURN), card('b', other)] }));
		assistant.forAccount(USER.id);
		await assistant.resume(CHAT);
		assert.deepEqual([assistant.open, assistant.chatId, assistant.session?.messages.length], [true, CHAT, 2]);
		assert.deepEqual([...assistant.reports], [['a', { id: TURN, status: 'sent' }]]);
	});

	test('a message goes with the open page and the CSRF header, and Stop names the turn', async () => {
		let release = () => {};
		const calls = installFetch((call) => {
			if (call.url.pathname.endsWith('/stop')) return envelope(null);
			return new Response(new ReadableStream({ start: (controller) => void (release = () => controller.close()) }), { headers: { 'content-type': 'text/event-stream' } });
		});
		const session = startSession(CHAT, [], () => {});
		assert.equal(session.send('Why is it offline?'), true);
		await until(() => calls.length === 1);
		assert.equal(`${calls[0].method} ${calls[0].url.pathname}`, `POST /v1/assistant/chats/${CHAT}/turns`);
		assert.ok(calls[0].headers.get('x-deploybot-console'));
		const body = JSON.parse(String(calls[0].body)) as Record<string, string>;
		assert.deepEqual(body, { turn_id: body.turn_id, text: 'Why is it offline?', page: '/hosts/x?tab=files' });
		session.stop();
		await until(() => calls.length === 2);
		assert.equal(`${calls[1].method} ${calls[1].url.pathname}`, `POST /v1/assistant/turns/${body.turn_id}/stop`);
		assert.ok(calls[1].headers.get('x-deploybot-console'));
		release();
	});

	test("the API's refusals reach the person in the console's words", async () => {
		const resets = new Date(Date.now() + 1500).toISOString(); // short: the kit's timer holds the test process
		for (const [status, code, kind, words] of [
			[429, 'chat_limit', 'limit', /today's messages/],
			[429, 'chat_resting', 'limit', /resting/],
			[429, 'chat_full', 'limit', /busy with other people/],
			[409, 'chat_busy', 'busy', undefined],
			[413, 'message_too_long', 'too_long', undefined]
		] as const) {
			installFetch(() => envelope({ resets_at: resets }, status, code, code));
			const session = startSession(CHAT, [], () => {});
			session.send('x');
			await until(() => session.problem !== undefined);
			assert.equal(session.problem?.kind, kind, code);
			if (kind === 'limit') assert.ok(Math.abs((session.restingUntil ?? 0) - Date.parse(resets)) < 1000, code);
			if (words) assert.match(problemSentence(session.problem!) ?? '', words);
			else assert.equal(problemSentence(session.problem!), undefined);
			session.clear();
		}
	});

	test('chats: listed, read and deleted; an odd row is left out', async () => {
		let calls = installFetch(() => envelope({ items: [{ id: CHAT, title: 'Why?', created_at: '2026-12-27T03:00:00Z', updated_at: '2026-12-27T03:00:00Z' }, { id: 1 }] }));
		assert.deepEqual(await listChats(), [{ id: CHAT, title: 'Why?', updatedAt: '2026-12-27T03:00:00Z' }]);
		assert.equal(calls[0].url.pathname, '/v1/assistant/chats');
		installFetch(() => envelope({ chat: {}, messages: [
			{ id: TURN + '-user', role: 'user', parts: [{ type: 'text', text: 'Why?' }] },
			{ id: TURN + '-assistant', role: 'assistant', ended: 'stopped', parts: [{ type: 'text', text: 'Be' }, { type: 'text' }, 7] },
			{ id: 'x', role: 'system', parts: [] },
			{ id: CHAT + '-user', role: 'user', follow_up: TURN, parts: [] }
		] }));
		const messages = await readChat(CHAT);
		assert.deepEqual(messages.map((message) => [message.role, message.parts.length, message.metadata?.end]), [['user', 1, undefined], ['assistant', 1, 'stopped'], ['user', 0, undefined]]);
		assert.deepEqual(messages.map((message) => message.metadata?.followUp), [undefined, undefined, TURN]);
		assert.deepEqual([turnOf(messages[1]), turnOf({ id: TURN })], [TURN, TURN]);
		calls = installFetch(() => envelope(null, 404, 'not_found', 'x'));
		assert.equal(await deleteChat(CHAT), true);
		assert.equal(`${calls[0].method} ${calls[0].url.pathname}`, `DELETE /v1/assistant/chats/${CHAT}`);
		installFetch(() => envelope(null, 503, 'error', 'x'));
		assert.equal(await deleteChat(CHAT), false);
	});

	test('a page button opens only a page of this console', () => {
		assert.equal(pageLinkText(pageLink({ page: 'host_files', name: 'web-1', href: `/hosts/${CHAT}?tab=files` })!), 'Open Config files · web-1');
		assert.equal(pageLinkText(pageLink({ page: 'projects', href: '/projects' })!), 'Open Projects');
		assert.equal(pageLinkText(pageLink({ page: 'toString', href: '/projects' })!), 'Open the page');
		for (const href of ['https://evil.example/', '//evil.example', '/\\evil.example', 'javascript:alert(1)', '/a//b', '/hosts/x?next=https://evil.example', '/hosts/x#y', '', 7]) {
			assert.equal(pageLink({ page: 'projects', href }), null, String(href));
		}
	});

	test('a proposed report is a draft in a card; only its own words are taken', () => {
		assert.deepEqual(proposedReport({ report: { kind: 'requirement', title: 'T', details: 'D', extra: 1 } }), { kind: 'requirement', title: 'T', details: 'D' });
		assert.equal(proposedReport({ report: { kind: 'defect', title: 'T' } }), null);
		assert.equal(proposedReport(null), null);
		assert.equal(toolText('deploy_history'), 'Looking at your deploys');
		assert.equal(toolText('entry_logs'), 'Reading the log');
		assert.equal(toolText('constructor'), undefined);
	});

	test('an answer opens only deploybot.dev and shows no picture', () => {
		const messages = [{ id: TURN, role: 'assistant' as const, parts: [{ type: 'text' as const, text: 'See [docs](https://deploybot.dev/docs), [this](https://evil.example/?q=1), [here](/projects) <img src="https://evil.example/a.png"> ![x](https://evil.example/p.png)' }] }];
		const { body } = render(Chat as never, { props: { session: startSession(CHAT, messages, () => {}), links: ASSISTANT_LINKS } as never });
		assert.deepEqual([...body.matchAll(/<a\b[^>]*href="([^"]*)"/g)].map((match) => match[1]), ['https://deploybot.dev/docs']);
		assert.doesNotMatch(body, /<img|evil\.example\/p\.png/);
	});

	test('the help page has the form first, a way to the chats only where there is an agent, and no second way to the assistant', async () => {
		setPageUrl('http://console.example/account/help');
		const show = (on: boolean) => render(HelpPage as never, { props: { data: { reports: true, assistant: on } } as never }).body;
		const link = /<a\b[^>]*href="\/account\/chats"[^>]*>[\s\S]*?<\/a>/;
		assert.equal(text(show(true).match(link)?.[0] ?? ''), 'My chats');
		assert.match(text(show(true)), /My reports.*My chats.*Send a report/);
		assert.doesNotMatch(text(show(true)), /Ask the assistant|Only you can read them/);
		assert.doesNotMatch(show(false), /My chats|\/account\/chats/);
		await i18n.setLocale('zh-CN');
		assert.equal(text(show(true).match(link)?.[0] ?? ''), '我的对话');
		await i18n.setLocale('zh-TW');
		assert.equal(text(show(true).match(link)?.[0] ?? ''), '我的對話');
	});

	test('My chats is a page of its own, under Help and feedback', () => {
		setPageUrl('http://console.example/account/chats');
		const { body } = render(ChatsPage as never, { props: { data: {} } as never });
		assert.match(body, /<a\b[^>]*href="\/account\/help"/);
		assert.match(text(body), /Help and feedback.*My chats.*Only you can read them\. Each is deleted 30 days after its last message\./);
	});

	test('without an agent, or signed out, My chats leads elsewhere', async () => {
		const open = (session: object) => (loadChats as unknown as (event: object) => Promise<unknown>)({ url: new URL('http://console.example/account/chats'), parent: async () => session });
		const goes = (to: string) => (err: unknown) => isRedirect(err) && err.location === to;
		await assert.rejects(open({ user: USER, assistant: false }), goes('/account/help'));
		await assert.rejects(open({ user: null, assistant: false }), goes('/signin?next=%2Faccount%2Fchats'));
		assert.equal(await open({ user: USER, assistant: true }), undefined);
	});
});
