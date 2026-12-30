// Approval pages open compact (docs/spec-approval-compact.md). The database, restore and move pages: databases.test.ts.
import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import type { SetupAfter } from '../src/lib/setup-after.ts';
import { parseSetupRequest } from '../src/lib/setup-request.ts';
import ConnectPage from '../src/routes/connect/[id]/+page.svelte';
import CopyPage from '../src/routes/copy/[id]/+page.svelte';
import DevicePage from '../src/routes/device/+page.svelte';
import EnrollPage from '../src/routes/enroll/+page.svelte';
import HostsPage from '../src/routes/enroll/[id]/+page.svelte';
import FillFilePage from '../src/routes/fill-file/[id]/+page.svelte';
import FillPage from '../src/routes/fill/[id]/+page.svelte';
import ConsentPage from '../src/routes/oauth/consent/+page.svelte';
import RemovePage from '../src/routes/remove/[id]/+page.svelte';
import SetupPage from '../src/routes/setup/[id]/+page.svelte';
import SqlPage from '../src/routes/sql/[id]/+page.svelte';
import UnlockPage from '../src/routes/unlock/[id]/+page.svelte';
import { checkCompact, inFull, ORG, PROJECT, SHELL } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const AT = '2026-12-24T18:00:00Z';
const HOST = '22222222-3333-4444-8555-666666666666';
const draw = (page: unknown, data: object, path = '/x/x') => {
	setPageUrl(`http://console.example${path}`);
	return render(page as never, { props: { data: { ...SHELL, message: null, ...data }, form: null } as never }).body;
};
const project = { project_id: PROJECT.id, project_name: 'Lab', reason: 'Because', expires_at: AT, state: 'pending' };
const story = /What the agent says it is for/;

describe('setup', () => {
	const row = (step: string, detail: object, now: object = {}) => ({ step, state: 'proposed', error_code: null, message: null, detail, now: { can_run: true, ...now } });
	const request = (...steps: object[]) => {
		const parsed = parseSetupRequest({
			state: 'pending', org_id: ORG.id, org_name: 'Home Lab', project_id: PROJECT.id, project_name: 'Lab', project_slug: 'lab',
			host: { id: HOST, name: 'us1', status: 'online', agent_version: '0.2.26' }, reason: 'Because', expires_at: AT, steps
		});
		assert.ok(parsed);
		return parsed;
	};
	const deploy = row('host_access', { level: 'deploy' }, { current_level: null });
	const metrics = row('host_access', { level: 'metrics' }, { current_level: null });
	const page = (after: SetupAfter, ...steps: object[]) => () => draw(SetupPage, { view: 'form', request: request(...steps), after });
	const allows = (...projects: string[]): SetupAfter => ({ policy: { managed: true, images: ['ghcr.io/acme/*'], projects }, projects: { [PROJECT.id]: { members: 2, entries: [] } } });

	test('what Deploy access means and a host that does not allow the project stay in view', () => {
		checkCompact('allowed', page(allows('lab'), deploy), [/members and their AI agents can deploy, restart, stop and remove the project's containers there, and read their logs/, /Give Deploy access Decline/], [story, /This link works until/, /The policy file \(runner\.toml\) and its allow lists stay as they are/]);
		checkCompact('refused', page(allows('other'), deploy), [/does not allow/]);
		checkCompact('metrics', page(allows('lab'), metrics), [/command lines, which can hold secrets/]);
	});

	test('a fact that could not be read stays in view', () => {
		checkCompact('unread', page({ policy: null, projects: {} }, deploy), [/Images this host allows: Could not be read/]);
	});

	test('several steps keep their boxes', () => {
		const count = (html: string) => html.match(/role="checkbox"/g)?.length;
		const two = page(allows('lab'), deploy, row('domain', { domain_id: 'd', pattern: 'ops' }, { domain: 'example.com', name: 'ops.example.com', rows: [] }));
		assert.equal(count(two()), 2);
		assert.equal(count(inFull(two)), 2);
		checkCompact('two', two, [/ops\.example\.com/]);
	});
});

test('unlock: what the app can do, that it named itself, and the code; who may only decline sees the app too', () => {
	const request = { ...project, org_name: 'Home Lab', code: 'ABCD-EFGH', until: null, protected: true, can_approve: true, minutes: 30, client: { name: 'Claude', connected_at: AT, last_used_at: null, new: false } };
	const page = (over: object) => () => draw(UnlockPage, { view: 'form', request: { ...request, ...over } });
	checkCompact('unlock', page({}), [/“Claude” can change “Lab” It can deploy, restart, stop and edit in this project without asking again\./, /30 minutes/, /ABCD-EFGH/, /The app chose its name itself\./], [story, /Connected /, /Expires/]);
	const html = page({ can_approve: false })();
	assert.match(html, />Claude<\/dd>/);
	assert.doesNotMatch(html, /data-slot="approval-effects"/);
});

test('change a database: the statements in full, the try and the danger stay in view', () => {
	const request = {
		...project, kind: 'change', sql: "delete from orders\nwhere note = '<b>old</b>'", run: null, database: 'shop', login: { which: 'full', ref: 'app.URL', privileged: true }, code: 'ABCD-EFGH', until: null, blocked: '', minutes: 30,
		client: { name: 'Claude', connected_at: AT, last_used_at: null, new: false }
	};
	const page = (over: object, view = 'form') => () => draw(SqlPage, { view, request: { ...request, ...over } });
	checkCompact('sql change', page({}), [/delete from orders where note = '&lt;b>old&lt;\/b>'/, /Try first/, /Run and keep Decline/, /An AI agent wrote these statements/, /use files and run programs/, /The data in shop can change/, /ABCD-EFGH/], [story, /Expires/]);
	const html = page({ blocked: 'its settings changed' })();
	assert.match(html, /delete from orders/);
	assert.doesNotMatch(html, /Try first|Run and keep/);
	const run = { id: '77777777-7777-4777-8777-777777777777', kind: 'change', sql: 'x', via: 'console', state: 'failed', wait: null, reason: { code: 'unknown', msg: 'nobody saw the end' }, error: null, person: 'Ada', client_name: 'Claude', created_at: AT, unguarded: false, statements: [] };
	assert.match(page({ state: 'approved', run }, 'approved')(), /nobody saw the end/);
});

test('read a database: what the agent will see, the login and the code; a blocked one can only be declined', () => {
	const request = {
		...project, kind: 'access', sql: '', run: null, database: 'shop', login: { which: 'read', ref: 'app.READ_URL', privileged: false }, code: 'ABCD-EFGH', until: null, blocked: '', minutes: 30,
		client: { name: 'Claude', connected_at: AT, last_used_at: null, new: true }
	};
	const page = (over: object) => () => draw(SqlPage, { view: 'form', request: { ...request, ...over } });
	checkCompact('sql', page({}), [/“Claude” can read shop/, /can include personal data and secrets kept in this database, and it goes to the agent's AI provider/, /less than a day ago/, /30 minutes/, /ABCD-EFGH/], [story, /Expires/, /app\.READ_URL, which can only read/]);
	const html = page({ blocked: 'its settings changed' })();
	assert.match(html, /its settings changed/);
	assert.match(html, /Decline/);
	assert.doesNotMatch(html, /Allow for 30 minutes/);
});

test('remove: what still runs, and that it is for good', () => {
	const item = { id: 'h1', name: 'pi9', state: 'proposed', error: null, now: { status: 'offline', last_seen_at: AT, agent_version: '0.2.26', always_on: true, projects: [], services: [], services_total: 0, can_run: true, why: null } };
	checkCompact('remove', () => draw(RemovePage, { view: 'form', request: { state: 'pending', org_id: ORG.id, org_name: 'Home Lab', reason: 'Because', expires_at: AT, items: [item] } }),
		[/its containers keep running until you stop them there/, /For good A machine has to be enrolled again/, /pi9/], [story, /Expires/, /Approve stops and starts nothing there/]);
});

test('copy: both places, when they are used, and every key', () => {
	const request = { state: 'pending', from: { project_id: 'p2', project_name: 'Forge', set: 'a' }, to: { project_id: PROJECT.id, project_name: 'Lab', set: 'b' }, org_name: 'Home Lab', reason: 'Because', expires_at: AT, keys: [{ from: 'K1', to: 'K2', state: 'proposed', can_copy: true, why: null }] };
	checkCompact('copy', () => draw(CopyPage, { view: 'form', request }),
		[/Into env set “b” of project “Lab”, from env set “a” of project “Forge”\. Stored encrypted\. Its services can use them from their next deploy\./, /K1 saved as K2/, /They are not shown/], [story, /Expires/]);
});

test('connect: what the login is used for, and the login it replaces', () => {
	const request = { ...project, current_login: { source: 'github', username: 'octo' } };
	checkCompact('connect', () => draw(ConnectPage, { view: 'form', request, note: null, connectedEnded: false }),
		[/The project's deploys use it to pull private images\./, /This replaces the current ghcr\.io login \(connected as octo\)\./], [story, /Registry ghcr\.io/, /Connecting changes nothing there\./]);
});

test('fill: the set, the key and a value that is lost; a file that is not encrypted', () => {
	checkCompact('value', () => draw(FillPage, { view: 'form', request: { ...project, set: 'app', key: 'API_KEY', values: [{ key: 'API_KEY', plain: false, replace: true, generate: null }], entry: null, replace: true, generate: null } }),
		[/app/, /API_KEY, stored encrypted\. The old value cannot be recovered\./], [story, /Expires/]);
	const plain = { ...project, set: '', key: 'CLIENT_ID', values: [{ key: 'CLIENT_ID', plain: true, replace: false, generate: null }], entry: 'web', replace: false, plain: true, generate: null };
	checkCompact('plain entry', () => draw(FillPage, { view: 'form', request: plain }),
		[/CLIENT_ID, saved as readable text, not encrypted\./, /This value will not be hidden\./, /Everyone who can open the entry web can read it/, /press Decline and ask the agent for a secret link/], [story, /Expires/]);
	checkCompact('plain set', () => draw(FillPage, { view: 'form', request: { ...plain, set: 'app', entry: null } }),
		[/This value will not be hidden\./, /Owners and admins of this project and its organization can read it in Settings\./]);
	checkCompact('file', () => draw(FillFilePage, { view: 'form', request: { ...project, name: 'a.conf', secret: false } }),
		[/a\.conf, stored as a plain file, not encrypted\./], [story, /Expires/]);
});

test('new hosts: the machine and its code, and when a project can deploy there', () => {
	const host = { user_code: 'BCDF-GHJK', status: 'pending', expires_at: AT, hostname: 'pi9', os: 'linux', arch: 'arm64', agent_version: '0.2.26', remote_addr: '203.0.113.9', created_at: AT, org_id: null, host_id: null };
	checkCompact('one', () => draw(EnrollPage, { request: host, code: host.user_code }),
		[/Approve only a host you are setting up right now\./, /pi9/, /linux arm64/, /203\.0\.113\.9/, /BCDF-GHJK/, /1 host joins “Home Lab” No project gets access\./], [/Asked/, /0\.2\.26/]);
	const machine = { hostname: 'pi9', os: 'linux', arch: 'arm64', agent_version: '0.2.26', remote_addr: '203.0.113.9', created_at: AT, new_name: 'pi9', name_taken: false, unlike: null, unlike_minutes: 0 };
	const request = { state: 'pending', org_id: ORG.id, org_name: 'Home Lab', grants: [{ project_id: PROJECT.id, level: 'deploy' }], projects: [{ id: PROJECT.id, name: 'Lab' }], asked_by: { name: 'Claude', host: 'claude.ai' }, reason: 'Because', expires_at: AT, items: [{ code: 'BCDF-GHJK', state: 'waiting', host: null, error: null, can_run: true, why: null, machine }] };
	checkCompact('several', () => draw(HostsPage, { view: 'form', request, hosts: [] }),
		[/its deploys, with their secrets, can go there when the host allows it/, /Asked by Claude/, /203\.0\.113\.9/, /BCDF-GHJK/, /Approve only machines you or your agent set up/], [story, /Expires/]);
});

test('app sign-in: what the app can do and cannot do, and the code', () => {
	const can = /can deploy, restart and stop services/;
	const cannot = /cannot change organizations, members or host access/;
	const device = { client_name: 'Claude', user_code: 'BCDF-GHJK', status: 'pending', expires_at: AT };
	checkCompact('device', () => draw(DevicePage, { device, code: device.user_code }), [can, cannot, /BCDF-GHJK/], [/You can revoke it in Connected apps/]);
	checkCompact('consent', () => draw(ConsentPage, { request: { id: 'r', client: { name: 'Claude', verified: true }, redirect_host: 'claude.ai', projects_count: 1, remembered: false } }), [can, cannot]);
	for (const html of [draw(DevicePage, { device: { ...device, status: 'approved' }, code: device.user_code }), draw(RemovePage, { view: 'missing', request: null })]) assert.doesNotMatch(html, /approval-view/);
});
