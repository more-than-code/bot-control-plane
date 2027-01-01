// The approve pages stand alone and say who the approval is for (docs/spec-approve-pages.md).
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { after, afterEach, describe, test } from 'node:test';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import ConnectPage from '../src/routes/connect/[id]/+page.svelte';
import CopyPage from '../src/routes/copy/[id]/+page.svelte';
import DatabasePage from '../src/routes/database/[id]/+page.svelte';
import DevicePage from '../src/routes/device/+page.svelte';
import EnrollPage from '../src/routes/enroll/+page.svelte';
import FillFilePage from '../src/routes/fill-file/[id]/+page.svelte';
import HostApprovalPage from '../src/routes/enroll/[id]/+page.svelte';
import FillPage from '../src/routes/fill/[id]/+page.svelte';
import RootLayout from '../src/routes/+layout.svelte';
import ConsentPage from '../src/routes/oauth/consent/+page.svelte';
import RemovePage from '../src/routes/remove/[id]/+page.svelte';
import SetupPage from '../src/routes/setup/[id]/+page.svelte';
import { accountName, appWho, enrollWho, fileWho, githubWho, projectRole, setupWho, valueWho, type Me } from '../src/lib/approval-who.ts';
import { isBareRoute } from '../src/lib/bare-route.ts';
import { i18n } from '../src/lib/i18n.ts';
import { switchAccount, switchLocation } from '../src/lib/switch-account.ts';
import { envelope, inFull, installFetch, SHELL } from './harness.ts';
import { setPageUrl, setRouteId } from './stubs/app-state.ts';

const BARE = ['/backup-storage/[id]', '/connect/[id]', '/copy-volume/[id]', '/copy/[id]', '/database/[id]', '/device', '/enroll', '/enroll/[id]', '/fill-file/[id]', '/fill/[id]', '/host-command/[id]', '/host-session/[id]', '/move/[id]', '/oauth/consent', '/remove/[id]', '/restore/[id]', '/save/alerts', '/save/log-limit', '/setup/[id]', '/sql/[id]', '/unlock/[id]'];
const savedFetch = globalThis.fetch;

function text(html: string): string {
	return html
		.replace(/<!--[\s\S]*?-->/g, '')
		.replace(/<[^>]+>/g, ' ')
		.replace(/&amp;/g, '&')
		.replace(/\s+/g, ' ')
		.trim();
}

const me = (over: Partial<Me> = {}): Me => ({
	user: { name: 'Ada', email: 'ada@example.com' },
	orgs: [{ id: 'o1', name: 'Acme', role: 'owner' }],
	projects: [{ id: 'p1', org_id: 'o1', org_name: 'Acme', role: 'admin', via: 'member' }],
	...over
});
const inProject = { project_id: 'p1', project_name: 'Lab' };

describe('which routes stand alone', () => {
	test('exactly the nineteen approve pages and the two save pages, of every route folder there is', () => {
		const routes = (readdirSync(new URL('../src/routes/', import.meta.url), { recursive: true }) as string[])
			.filter((file) => file.endsWith('+page.svelte'))
			.map((file) => `/${file.slice(0, -'+page.svelte'.length)}`.replace(/\/$/, '') || '/');
		assert.ok(routes.length > 15, `${routes.length} routes found`);
		assert.deepEqual(routes.filter(isBareRoute).sort(), BARE);
		assert.equal(isBareRoute(null), false);
		assert.equal(isBareRoute('/invite/[token]'), false);
	});

	const layout = (route: string) => {
		setRouteId(route);
		setPageUrl('http://console.example/x');
		const children = createRawSnippet(() => ({ render: () => '<p>child</p>' }));
		return render(RootLayout, { props: { children, data: { ...SHELL, timeZone: 'UTC', whatsNew: null } } }).body;
	};
	after(() => setRouteId(null));

	test('an approve page has the logo and the page: no menus, bell, account menu or footer; other pages keep them', () => {
		for (const route of BARE) {
			const html = layout(route);
			assert.match(html, /child/);
			assert.match(html, /href="\/projects" aria-label="Deploybot"/);
			assert.doesNotMatch(html, /aria-label="Organization: |data-slot="notifications-bell|deploybot\.dev\/privacy|Ada|favicon\.svg/, route);
		}
		const html = layout('/projects');
		for (const part of [/aria-label="Organization: /, /aria-label="Notifications/, /deploybot\.dev\/privacy/, /Ada/]) assert.match(html, part);
	});
});

describe('the three lines', () => {
	afterEach(() => i18n.setLocale('en'));

	test('the role is the one that lets the person approve, whatever is selected in the app', () => {
		const role = (own: 'owner' | 'admin' | 'viewer', via: 'member' | 'org', org: 'owner' | 'admin' | 'member' | null) =>
			projectRole(
				me({
					orgs: org ? [{ id: 'other', name: 'Other', role: 'owner' }, { id: 'o1', name: 'Acme', role: org }] : [{ id: 'other', name: 'Other', role: 'owner' }],
					projects: [{ id: 'p1', org_id: 'o1', org_name: 'Acme', role: own, via }]
				}),
				{ id: 'p1', name: 'Lab' }
			);
		assert.equal(role('owner', 'member', null), 'Owner of “Lab”');
		assert.equal(role('admin', 'member', 'owner'), 'Admin of “Lab”');
		// Reached through the organization: `/v1/me` says admin of the project, and the person's role is the organization's.
		assert.equal(role('admin', 'org', 'owner'), 'Owner of “Acme”');
		assert.equal(role('admin', 'org', 'admin'), 'Admin of “Acme”');
		// An org owner who is a viewer member of the project still approves, as the org's owner.
		assert.equal(role('viewer', 'member', 'owner'), 'Owner of “Acme”');
		// Not known here: the API shows the page only to an owner or admin.
		assert.equal(role('viewer', 'member', 'member'), 'Owner or admin of “Lab”');
		assert.equal(projectRole(me({ projects: [] }), { id: 'p1', name: 'Lab' }), 'Owner or admin of “Lab”');
	});

	test('each page says who it is for, who it affects and as what', () => {
		const setup = { org_id: 'o1', org_name: 'Acme', projects: [{ name: 'Lab' }], host: { name: 'pi4' } };
		assert.deepEqual(setupWho(me(), setup), { scope: 'organization', owner: 'Acme', affects: 'Everyone in “Lab”, on pi4.', role: 'Owner of “Acme”', account: 'ada@example.com' });
		assert.equal(setupWho(me(), { ...setup, host: null }).affects, 'Everyone in “Lab”.');
		assert.equal(setupWho(me(), { ...setup, projects: [{ name: 'A' }, { name: 'B' }] }).affects, 'Everyone in these 2 projects, on pi4.');
		assert.equal(setupWho(me({ orgs: [] }), setup).role, 'Owner or admin of “Acme”');

		assert.deepEqual(valueWho(me(), { ...inProject, set: 'app', entry: null }), {
			scope: 'project', owner: 'Lab', note: 'Project in “Acme”', affects: 'The services in “Lab” that use env set app.', role: 'Admin of “Lab”', account: 'ada@example.com'
		});
		assert.equal(valueWho(me(), { ...inProject, set: '@web', entry: 'web' }).affects, 'The entry web in “Lab”.');
		assert.equal(fileWho(me(), inProject).affects, 'The services in “Lab” that use this file.');
		assert.equal(githubWho(me(), inProject).affects, 'Deploys of “Lab”: they pull private images with your GitHub login.');
		// No organization name (an older API): the kit's plain "Project".
		assert.equal((fileWho(me({ projects: [] }), inProject) as { note?: string }).note, undefined);

		assert.deepEqual(appWho(me(), 'Claude'), {
			scope: 'account', owner: 'Your Deploybot account', affects: 'You: “Claude” can act as you in every project you can open.', role: 'Yourself', account: 'ada@example.com'
		});
		assert.equal(accountName({ name: 'Ada', email: '' }), 'Ada');
		assert.equal(accountName(null), '');
	});

	test('a host goes to the organization picked in the form', () => {
		assert.deepEqual(enrollWho(me(), '', []), {
			scope: 'organization', owner: 'No organization chosen yet', note: '', affects: 'Choose the organization this host joins.',
			role: 'Owner or admin of the organization you choose', account: 'ada@example.com'
		});
		const picked = enrollWho(me(), 'o1', []);
		assert.deepEqual([picked.owner, picked.affects, picked.role], ['Acme', 'The owners and admins of “Acme”, who manage this host.', 'Owner of “Acme”']);
		assert.equal(enrollWho(me(), 'o1', ['Lab']).affects, 'The owners and admins of “Acme”, who manage this host, and everyone in “Lab”.');
		assert.match(enrollWho(me(), 'o1', ['Lab', 'Shop', 'Blog']).affects, /and everyone in “Lab”, “Shop”, “Blog”\.$/);
	});
});

describe('names somebody chose', () => {
	const BAD = 'Lab” can do nothing. “Ok';
	const SHOWN = 'LabU+201D can do nothing. U+201COk';

	test('a name from the layout or an app cannot close the quotation marks around it', () => {
		assert.equal(appWho(me(), BAD).affects, `You: “${SHOWN}” can act as you in every project you can open.`);
		const data = me({ orgs: [{ id: 'o1', name: BAD, role: 'owner' }], projects: [{ id: 'p1', org_id: 'o1', org_name: BAD, role: 'viewer', via: 'org' }] });
		const picked = enrollWho(data, 'o1', [BAD]);
		assert.deepEqual([picked.owner, picked.role], [SHOWN, `Owner of “${SHOWN}”`]);
		assert.equal(picked.affects, `The owners and admins of “${SHOWN}”, who manage this host, and everyone in “${SHOWN}”.`);
		const file = fileWho(data, inProject) as { note?: string; role: string };
		assert.deepEqual([file.note, file.role], [`Project in “${SHOWN}”`, `Owner of “${SHOWN}”`]);
	});

	test('every request reads its project and organization names through nameField', () => {
		const lib = new URL('../src/lib/', import.meta.url);
		// setup-request.ts calls visibleName itself, tested in approval-effects.test.ts.
		const files = readdirSync(lib).filter((file) => /^(?!setup)[a-z]+-request\.ts$|^host-approval\.ts$/.test(file));
		assert.ok(files.length >= 9, files.join(' '));
		for (const file of files) {
			const source = readFileSync(new URL(file, lib), 'utf8');
			assert.doesNotMatch(source, /[tT]ext\([^)]*'(?:\w+_)?(?:project|org)_name'/, file);
		}
	});
});

describe('the pages', () => {
	const AT = '2026-12-24T18:00:00Z';
	const project = { project_id: SHELL.projects[0]?.id, project_name: 'Lab', reason: '', expires_at: AT, state: 'pending' };
	const setup = { state: 'pending', org_id: SHELL.orgs[0]?.id, org_name: 'Home Lab', projects: [{ project_id: null, name: 'web', slug: 'web' }], host: null, hosts: [], reason: '', expires_at: AT, steps: [] };
	const removal = { state: 'pending', org_id: SHELL.orgs[0]?.id, org_name: 'Home Lab', reason: '', expires_at: AT, items: [{ id: 'h1', name: 'pi9', state: 'proposed', error: null, now: { status: 'offline', last_seen_at: AT, agent_version: '0.2.26', always_on: true, projects: [], services: [], services_total: 0, can_run: true, why: null } }] };
	const copy = { state: 'pending', from: { project_id: 'p2', project_name: 'Forge', set: 'a' }, to: { project_id: SHELL.projects[0]?.id, project_name: 'Lab', set: 'b' }, org_name: 'Home Lab', reason: '', expires_at: AT, keys: [{ from: 'K', to: 'K', state: 'proposed', can_copy: true, why: null }] };
	const host = { user_code: 'BCDF-GHJK', status: 'pending', expires_at: AT, hostname: 'pi9', os: 'linux', arch: 'arm64', agent_version: null, remote_addr: '203.0.113.9', created_at: null, org_id: null, host_id: null };
	const hosts = { state: 'pending', org_id: SHELL.orgs[0]?.id, org_name: 'Home Lab', grant: null, projects: [], asked_by: null, reason: '', expires_at: AT, items: [{ code: 'BCDF-GHJK', state: 'waiting', host: null, error: null, can_run: true, why: null, machine: { hostname: 'pi9', os: 'linux', arch: 'arm64', agent_version: '0.2.26', remote_addr: '203.0.113.9', created_at: AT, new_name: 'pi9', name_taken: false, unlike: null, unlike_minutes: 0 } }] };
	const device = { client_name: 'Claude', user_code: 'BCDF-GHJK', status: 'pending', expires_at: AT };
	const pages: Array<{ path: string; page: unknown; open: object; over: object; owner: string; role: string }> = [
		{ path: '/setup/x', page: SetupPage, open: { view: 'form', request: setup }, over: { view: 'missing', request: null }, owner: 'Home Lab Organization', role: 'Owner of “Home Lab”' },
		{ path: '/remove/x', page: RemovePage, open: { view: 'form', request: removal }, over: { view: 'missing', request: null }, owner: 'Home Lab Organization', role: 'Owner of “Home Lab”' },
		{ path: '/fill/x', page: FillPage, open: { view: 'form', request: { ...project, set: 'app', key: 'K', values: [{ key: 'K', plain: false, replace: false, generate: null }], entry: null, replace: false, generate: null } }, over: { view: 'missing', request: null }, owner: 'Lab Project in “Home Lab”', role: 'Owner of “Lab”' },
		{ path: '/fill-file/x', page: FillFilePage, open: { view: 'form', request: { ...project, name: 'a.conf', secret: true } }, over: { view: 'missing', request: null }, owner: 'Lab Project in “Home Lab”', role: 'Owner of “Lab”' },
		{ path: '/connect/x', page: ConnectPage, open: { view: 'form', request: { ...project, current_login: null }, note: null, connectedEnded: false }, over: { view: 'missing', request: null, note: null, connectedEnded: false }, owner: 'Lab Project in “Home Lab”', role: 'Owner of “Lab”' },
		{ path: '/copy/x', page: CopyPage, open: { view: 'form', request: copy }, over: { view: 'missing', request: null }, owner: 'Lab Project in “Home Lab”', role: 'Owner of “Lab”' },
		{ path: '/device?code=BCDF-GHJK', page: DevicePage, open: { device, code: 'BCDF-GHJK' }, over: { device: { ...device, status: 'approved' }, code: 'BCDF-GHJK' }, owner: 'Your Deploybot account', role: 'Yourself' },
		{ path: '/enroll?code=BCDF-GHJK', page: EnrollPage, open: { request: host, code: 'BCDF-GHJK' }, over: { request: { ...host, status: 'denied' }, code: 'BCDF-GHJK' }, owner: 'Home Lab Organization', role: 'Owner of “Home Lab”' },
		{ path: '/enroll/x', page: HostApprovalPage, open: { view: 'form', request: hosts }, over: { view: 'missing', request: null }, owner: 'Home Lab Organization', role: 'Owner of “Home Lab”' },
		{ path: '/oauth/consent?request=r', page: ConsentPage, open: { request: { id: 'r', client: { name: 'Claude', verified: true }, redirect_host: 'claude.ai', projects_count: 1, remembered: false } }, over: { request: null }, owner: 'Your Deploybot account', role: 'Yourself' }
	];
	const show = (page: unknown, data: object) => render(page as never, { props: { data: { ...SHELL, message: null, ...data }, form: null } as never }).body;

	test('open: the lines stand above the buttons; decided or not found: they are gone; the links stay in both', () => {
		for (const { path, page, open, over, owner, role } of pages) {
			setPageUrl(`http://console.example${path}`);
			const html = inFull(() => show(page, open));
			const lines = html.indexOf('data-slot="approval-who"');
			assert.ok(lines > 0, `${path}: the lines show`);
			assert.ok(lines < html.indexOf('type="submit"'), `${path}: above the buttons`);
			const said = text(html);
			assert.ok(said.includes(`Approving for ${owner} Who it affects `), `${path}: ${said}`);
			assert.ok(said.includes(`You approve as ${role} Signed in as ada@example.com`), `${path}: ${said}`);
			const after = show(page, over);
			assert.equal(after.includes('approval-who'), false, `${path}: no lines once it is over`);
			for (const state of [html, after]) {
				assert.equal(state.match(/href="\/projects"/g)?.length, 1, `${path}: one way back`);
				assert.match(text(state), /Not ada@example\.com\? Sign out and use another account$/, path);
			}
		}
	});

	test('a person who administers no organization is told so on /enroll, without lines about approving', () => {
		const html = show(EnrollPage, { request: host, code: 'BCDF-GHJK', orgs: [{ id: 'o', name: 'X', role: 'member' }] });
		assert.match(html, /Only an organization owner or admin can approve a host/);
		assert.equal(html.includes('approval-who'), false);
	});

	test('with several organizations nothing is picked: the lines say so and Approve is off', () => {
		const html = show(EnrollPage, { request: host, code: 'BCDF-GHJK', orgs: [{ id: 'o1', name: 'X', role: 'owner' }, { id: 'o2', name: 'Y', role: 'admin' }] });
		assert.match(text(html), /No organization chosen yet Who it affects Choose the organization this host joins\./);
		assert.match(html, /<button(?=[^>]*type="submit")(?=[^>]*\sdisabled)[^>]*>(?:<!--.*?-->)*Approve host/);
	});

	test('a decided setup request still names its organization', () => {
		assert.match(text(show(SetupPage, { view: 'approved', request: { ...setup, state: 'approved' } })), /Organization Home Lab/);
	});
});

describe('sign out and use another account', () => {
	after(() => {
		globalThis.fetch = savedFetch;
	});
	const url = new URL('http://console.example/oauth/consent?request=abc&/approve');

	test('sign-in comes back to the same request, and nothing else in the address does', () => {
		const next = (path: string) => decodeURIComponent(switchLocation(new URL(path, 'http://console.example')).slice('/signin?next='.length));
		assert.equal(next('/oauth/consent?request=abc&/approve'), '/oauth/consent?request=abc');
		assert.equal(next('/device?code=BCDF-GHJK'), '/device?code=BCDF-GHJK');
		assert.equal(next('/connect/x?github=denied'), '/connect/x');
		assert.equal(next('/setup/x?next=//evil.example#y'), '/setup/x');
	});

	test('it ends the session first, then answers sign-in; a session already gone is fine', async () => {
		for (const answer of [() => envelope(null), () => envelope(null, 401, 'unauthorized', 'sign in')]) {
			const calls = installFetch(answer);
			assert.equal(await switchAccount(globalThis.fetch, url), `/signin?next=${encodeURIComponent('/oauth/consent?request=abc')}`);
			assert.deepEqual(calls.map((call) => [call.method, call.url.pathname]), [['POST', '/auth/signout']]);
		}
	});

	test('a failed sign-out does not go to sign-in: the page says so and stays', async () => {
		installFetch(() => envelope(null, 500, 'error', 'down'));
		await assert.rejects(switchAccount(globalThis.fetch, url));
		installFetch(() => {
			throw new Error('offline');
		});
		await assert.rejects(switchAccount(globalThis.fetch, url));
		const source = readFileSync(new URL('../src/lib/components/ApproveLinks.svelte', import.meta.url), 'utf8');
		assert.match(source, /catch \{\s*failed = true;/);
	});
});
