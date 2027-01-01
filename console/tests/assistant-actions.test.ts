// The changes the assistant prepares (docs/spec-deploy-agent.md, steps 2 and 3; api-v1 v1.124). The card and its rules are the
// kit's, tested there; here is what the console puts on it, what Confirm and Cancel send, and how each answer reads.
import assert from 'node:assert/strict';
import { after, afterEach, describe, mock, test } from 'node:test';
import type { ChatMessage } from '@more-than-code/product-kit-web/chat';
import { ChatAction } from '@more-than-code/product-kit-web/chat';
import { render } from 'svelte/server';
import { actionRecord, CARD_TOOLS, startActions } from '../src/lib/assistant-actions.ts';
import { startSession } from '../src/lib/assistant-session.ts';
import { assistant } from '../src/lib/assistant.svelte.ts';
import { toolText } from '../src/lib/assistant-words.ts';
import { i18n } from '../src/lib/i18n.ts';
import { provideGate } from '../src/lib/passkey-gate.ts';
import { actionChoice, keyGroupOf, keyState, keysRefusal, parseServerSettings } from '../src/lib/owner-settings.ts';
import { parseMe } from '../src/lib/shape.ts';
import { viaText } from '../src/lib/user-activity.ts';
import SavedKeys from '../src/routes/server-settings/SavedKeys.svelte';
import { envelope, installFetch, USER } from './harness.ts';

const CHAT = '00000000-0000-4000-8000-00000000000c';
const ACTION = '00000000-0000-4000-8000-0000000000a1';
const TURN = '00000000-0000-4000-8000-00000000000d';
const savedFetch = globalThis.fetch;
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/ class="[^"]*"/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();

const view = (more: object = {}) => ({
	id: ACTION, kind: 'deploy', project_id: CHAT, project: 'Shop', host_id: CHAT, host: 'pi1', entry: 'api',
	changes: [{ field: 'image', from: 'ghcr.io/kea/api:1.4.1', to: 'ghcr.io/kea/api:1.4.2' }],
	plan: 'will deploy api (ghcr.io/kea/api:1.4.2) on pi1', level: 'ordinary', passkey: false, state: 'waiting', outcome: '', detail: '',
	started_at: null, expires_at: new Date(Date.now() + 300_000).toISOString(), ...more
});
const message = (output: unknown, tool = 'prepare_deploy') => ({ id: `${TURN}-assistant`, role: 'assistant', parts: [{ type: `tool-${tool}`, toolCallId: 'call', state: 'output-available', input: {}, output }] }) as unknown as ChatMessage;

function chat(output: unknown, open = () => true) {
	const session = startSession(CHAT, [message(output)], () => {});
	const actions = startActions(session, CHAT, open);
	const card = { callId: 'call', name: 'prepare_deploy', input: {}, output, message: session.messages[0], latest: true };
	return { session, actions, card, shown: () => actions.shown(card)! };
}
const paths = (calls: ReturnType<typeof installFetch>) => calls.map((call) => `${call.method} ${call.url.pathname}`);
const FOLLOW_UP = `POST /v1/assistant/chats/${CHAT}/turns`;

describe('a change the assistant prepared', { concurrency: false }, () => {
	const savedLocation = globalThis.location;
	Object.assign(globalThis, { location: { pathname: '/projects', search: '' } });
	after(() => void Object.assign(globalThis, { fetch: savedFetch, location: savedLocation }));
	afterEach(async () => {
		mock.timers.reset();
		assistant.forAccount(null);
		await i18n.setLocale('en');
	});

	test('the card shows the stored change, every field in a row, in the three languages', async () => {
		const show = (more?: object) => {
			const { actions, card } = chat(view(more));
			return text(render(ChatAction as never, { props: { actions, card } as never }).body);
		};
		assert.match(show(), /Deploy api.*Changes a running service.*Project Shop Service api Host pi1.*1 change Image .*ghcr\.io\/kea\/api:1\.4\.1.*ghcr\.io\/kea\/api:1\.4\.2.*Confirm Cancel.*Nothing has changed yet.*will deploy api/);
		assert.match(show({ kind: 'stop', level: 'interrupts', changes: [] }), /Stop api.*Interrupts a running service/);
		assert.match(show({ passkey: true }), /This is protected\. Confirm with your passkey\..*Confirm with passkey/);
		await i18n.setLocale('zh-CN');
		assert.match(show(), /部署 api.*更改正在运行的服务.*项目 Shop 服务 api 主机 pi1.*1 项更改 镜像.*确认 取消/);
		await i18n.setLocale('zh-TW');
		assert.match(show(), /部署 api.*變更正在執行的服務.*專案 Shop 服務 api 主機 pi1.*1 項變更 映像檔.*確認 取消.*尚未有任何變更/);
	});

	test('names and reasons are text, and a new row has no value before it', () => {
		const { actions, card } = chat(view({ entry: '<img src=x>', changes: [{ field: 'image', to: '<b>x</b>' }], plan: '[x](https://evil.example)' }));
		const { body } = render(ChatAction as never, { props: { actions, card } as never });
		assert.doesNotMatch(body, /<img|<b>|href=/);
		assert.deepEqual(actionRecord(view({ changes: [{ field: 'image', to: 'a:1' }] }))?.changes, [{ label: 'Image', after: 'a:1' }]);
	});

	test('a change that cannot be shown whole is no card', () => {
		for (const more of [{ kind: 'delete_everything' }, { kind: 'toString' }, { level: 'fine' }, { state: 'new' }, { entry: '' }, { changes: [{ field: 'image' }] }, { changes: ['x'] }, { changes: 'x' }, { changes: null }, { changes: undefined },
			{ changes: [{ field: 'image', to: '' }] }, { changes: [{ field: 'image', to: 'x'.repeat(1001) }] }, { changes: [{ field: 'image', from: 5, to: 'x' }] }, { changes: [{ field: 'env:'.padEnd(401, 'A'), to: 'x' }] }, { expires_at: 5 }, { id: 7 }]) {
			assert.equal(actionRecord(view(more)), undefined, JSON.stringify(more));
		}
		for (const output of [null, 'x', { error: 'forbidden' }]) assert.equal(actionRecord(output), undefined);
	});

	test('a change of the setup: each field has its name, and what is taken away says so', async () => {
		const show = (more: object) => {
			const { actions, card } = chat(view(more));
			return text(render(ChatAction as never, { props: { actions, card } as never }).body);
		};
		const settings = { kind: 'change', host_id: null, host: '', changes: [
			{ field: 'env:LOG_LEVEL', from: 'info', to: 'debug' }, { field: 'env:OLD', from: 'x', to: '' }, { field: 'memory', to: '512 MB' }, { field: 'ports', from: 'port 80', to: 'port 81' }
		] };
		assert.match(show(settings), /Change the settings of api.*Changes settings only\. They count from the next deploy\..*Service api 4 changes Setting LOG_LEVEL .*info.*debug Setting OLD .*x.*Nothing.* Memory 512 MB Ports/i);
		assert.match(show({ ...settings, level: 'interrupts' }), /Check each line\./);
		assert.match(show({ kind: 'env', entry: 'shared', changes: [{ field: 'env:A', to: '1' }] }), /Change the settings in shared.*Env set shared/);
		assert.match(show({ kind: 'routes', level: 'interrupts', changes: [{ field: 'route:app.example.com/x', to: 'port 80' }] }), /Changes at once where visitors.*Web address app\.example\.com\/x port 80/);
		assert.match(show({ kind: 'health_checks', changes: [{ field: 'check:http 80', to: '/healthz' }] }), /Health check http 80 \/healthz/);
		assert.match(show({ kind: 'remove', level: 'highest', changes: [] }), /Remove api from pi1.*Stops the service on this host/);
		assert.match(show({ kind: 'delete', level: 'highest', changes: [] }), /Delete api.*cannot be undone/);
		const gone = { kind: 'delete', level: 'highest', changes: [{ field: 'route:app.example.com', from: 'port 80', to: '' }, { field: 'private_keys', from: '2 keys', to: '' }] };
		assert.match(show(gone), /its web addresses and its own secrets.*Web address app\.example\.com .*port 80.*Nothing.*Secrets kept for it alone .*2 keys.*Nothing/);
		assert.deepEqual([actionRecord(view(gone))?.impact.touches.secrets, actionRecord(view(settings))?.impact.touches.secrets], [true, false]);
		assert.match(show({ kind: 'copy', entry: 'api-2', changes: [{ field: 'copied_from', to: 'api' }] }), /Create api-2 as a copy.*Copied from api/);
		assert.match(show({ kind: 'create', changes: [{ field: 'something_new', to: 'x' }] }), /Create api.*Nothing starts yet.*something_new x/);
		await i18n.setLocale('zh-CN');
		assert.match(show(settings), /更改 api 的设置.*设置 LOG_LEVEL.*内存 512 MB 端口/);
		await i18n.setLocale('zh-TW');
		assert.match(show(settings), /變更 api 的設定.*設定 LOG_LEVEL.*記憶體 512 MB/);
	});

	test('how serious a change is comes from its kind, and the API can only raise it', () => {
		const level = (kind: string, value: string) => actionRecord(view({ kind, level: value }))?.impact.severity;
		assert.deepEqual(['version', 'deploy', 'restart', 'run', 'rollback', 'stop'].map((kind) => level(kind, 'ordinary')), ['low', 'medium', 'medium', 'medium', 'high', 'high']);
		assert.deepEqual(['create', 'change', 'copy', 'env', 'health_checks', 'routes', 'remove', 'delete'].map((kind) => level(kind, 'ordinary')), ['low', 'low', 'low', 'low', 'low', 'high', 'high', 'high']);
		assert.deepEqual([level('version', 'interrupts'), level('deploy', 'highest')], ['high', 'high']);
	});

	test('each end has its own words', () => {
		const end = (state: string, outcome: string, kind = 'deploy') => actionRecord(view({ state, outcome, kind }));
		assert.equal(end('done', 'succeeded')?.result, 'Deployed.');
		assert.equal(end('done', 'succeeded', 'stop')?.result, 'Stopped.');
		assert.equal(end('done', 'unchanged')?.result, 'Nothing to change: this was in place already.');
		assert.match(end('failed', 'rolled_back')?.result ?? '', /The one before runs again/);
		assert.match(end('failed', 'unknown')?.result ?? '', /it may have happened/);
		for (const outcome of ['error', 'constructor', '']) assert.equal(end('failed', outcome)?.result, 'It did not work.');
		assert.equal(end('withdrawn', '')?.state, 'replaced');
		assert.equal(end('waiting', '')?.result, undefined);
	});

	test('Confirm sends the action once with the CSRF header, shows its end and asks for the follow-up', async () => {
		const calls = installFetch((call) => (call.url.pathname.endsWith('/confirm') ? envelope(view({ state: 'done', outcome: 'succeeded' })) : new Response(null, { status: 204 })));
		const { actions, shown, session } = chat(view());
		await Promise.all([actions.confirm(ACTION), actions.confirm(ACTION)]);
		await session.idle();
		assert.deepEqual([shown().state, shown().record.result], ['done', 'Deployed.']);
		assert.deepEqual(paths(calls), [`POST /v1/assistant/actions/${ACTION}/confirm`, FOLLOW_UP]);
		assert.ok(calls[0].headers.get('x-deploybot-console'));
		const body = JSON.parse(String(calls[1].body)) as Record<string, string>;
		assert.deepEqual(body, { turn_id: body.turn_id, action_id: ACTION, page: '/projects' });
	});

	test('Cancel ends it, with no reply after it', async () => {
		const calls = installFetch(() => envelope(null));
		const { actions, shown } = chat(view());
		await actions.cancel(ACTION);
		assert.equal(shown().state, 'cancelled');
		assert.deepEqual(paths(calls), [`POST /v1/assistant/actions/${ACTION}/cancel`]);
	});

	test('a protected project asks for the passkey once, then confirms again', async () => {
		let checked = 0;
		let passes = true;
		const remove = provideGate({ check: async () => ((checked += 1), passes), step: async () => null });
		try {
			let calls = installFetch((call) => {
				if (!call.url.pathname.endsWith('/confirm')) return new Response(null, { status: 204 });
				return checked === 0 ? envelope(null, 403, 'step_up_required', 'x') : envelope(view({ state: 'done', outcome: 'succeeded' }));
			});
			const first = chat(view({ passkey: true }));
			await first.actions.confirm(ACTION);
			assert.deepEqual([checked, first.shown().state, paths(calls).filter((path) => path.endsWith('/confirm')).length], [1, 'done', 2]);

			passes = false;
			calls = installFetch(() => envelope(null, 403, 'step_up_required', 'x'));
			const second = chat(view({ passkey: true }));
			await second.actions.confirm(ACTION);
			assert.deepEqual([checked, second.shown().state, second.shown().error, calls.length], [2, 'waiting', 'passkey', 1]);
		} finally {
			remove();
		}
	});

	test('a card decided elsewhere shows how it is now; a lost answer does not say that nothing changed', async () => {
		installFetch((call) => (call.url.pathname.endsWith('/confirm') ? envelope(view({ state: 'failed', outcome: 'refused', detail: 'not allowed by runner.toml' }), 409, 'conflict', 'x') : new Response(null, { status: 204 })));
		const decided = chat(view());
		await decided.actions.confirm(ACTION);
		assert.deepEqual([decided.shown().state, decided.shown().record.result, decided.shown().record.resultText], ['failed', 'Refused. Nothing changed.', 'not allowed by runner.toml']);

		installFetch(() => envelope(null, 403, 'forbidden', 'x'));
		const off = chat(view());
		await off.actions.confirm(ACTION);
		assert.equal(off.shown().state, 'expired');

		installFetch(() => Promise.reject(new TypeError('network')) as never);
		const lost = chat(view());
		await lost.actions.confirm(ACTION);
		assert.deepEqual([lost.shown().state, lost.shown().error, lost.shown().unsure], ['waiting', 'no_answer', true]);
	});

	test('a deploy that still runs is asked after until it ends, only while its chat is open', async () => {
		mock.timers.enable({ apis: ['setTimeout'] });
		const settle = async () => {
			for (let i = 0; i < 30; i += 1) await new Promise((next) => setImmediate(next));
		};
		let state = 'running';
		let open = true;
		const calls = installFetch((call) => {
			if (call.method === 'POST') return new Response(null, { status: 204 });
			return envelope({ chat: {}, messages: [message(view({ state, outcome: state === 'done' ? 'succeeded' : '' }))] });
		});
		const running = chat(view({ state: 'running' }), () => open);
		mock.timers.tick(3000);
		await settle();
		assert.deepEqual([running.shown().state, calls.length], ['running', 1]);
		state = 'done';
		mock.timers.tick(3000);
		await settle();
		assert.equal(running.shown().state, 'done');
		assert.deepEqual(paths(calls), [`GET /v1/assistant/chats/${CHAT}`, `GET /v1/assistant/chats/${CHAT}`, FOLLOW_UP]);

		state = 'running';
		chat(view({ state: 'running' }), () => open);
		open = false;
		mock.timers.tick(3000);
		await settle();
		assert.equal(calls.length, 3);
	});

	test('the session says whether the assistant may change things, and its chat holds the cards', async () => {
		const me = { user: USER, projects: [], orgs: [] };
		assert.equal(parseMe({ ...me, assistant: { available: true, actions: true } })?.assistantActions, true);
		for (const value of [undefined, { available: true }, { available: false, actions: true }, { available: true, actions: 'yes' }]) assert.equal(parseMe({ ...me, assistant: value })?.assistantActions, false);
		installFetch(() => envelope(null));
		assistant.forAccount(USER.id, true);
		await assistant.show();
		assert.deepEqual([assistant.mayChange, assistant.actions?.session === assistant.session], [true, true]);
		assistant.forAccount(null, true);
		assert.deepEqual([assistant.mayChange, assistant.actions], [false, null]);
		for (const tool of CARD_TOOLS) assert.equal(toolText(tool), tool.startsWith('request_') ? 'Writing a request for you to approve' : 'Preparing a change');
	});

	test('the owner sees who it is on for; the choice is saved like a key, without a restart', async () => {
		const list = (more: object) => parseServerSettings({ features: [], settings: [{ name: 'BOT_ASSISTANT_ACTIONS', group: 'server', secret: false, set: false, default: 'off', editable: true, ...more }] })!;
		const show = (more: object) => text(render(SavedKeys as never, { props: { list: list(more), oncleared: () => {}, onvisitorkey: () => {}, onlost: () => false } as never }).body);
		assert.equal(keyGroupOf('assistant-actions'), 'assistant-actions');
		assert.deepEqual([actionChoice(list({})), actionChoice(list({ value: 'owner' })), actionChoice(list({ value: 'all' }))], ['off', 'owner', 'off']);
		assert.equal(keyState(list({}), 'assistant-actions'), 'none');
		assert.match(show({}), /Changes by the assistant Not set.*In effect: Nobody\. Set/);
		assert.match(show({ set: true, value: 'owner', origin: 'console' }), /Changes by the assistant Set.*In effect: Only you, the owner\. Replace Clear/);
		assert.match(show({ set: true, value: 'on', origin: 'host', editable: false }), /Set on the host.*In effect: Everyone who has the assistant\. This is set in the protected file/);
		assert.match(show({ pending: 'unused', reason: 'invalid', origin: 'console' }), /not in use.*cannot run with it/);
		assert.equal(keysRefusal(new Error('x'), 'assistant-actions', 'save'), null);
	});

	test("a person's activity names the assistant beside the other ways", () => {
		assert.equal(viaText(['assistant']), 'with the assistant');
		assert.equal(viaText(['assistant', 'mcp', 'console'], true), 'in the console and through an AI agent, with the assistant');
	});
});
