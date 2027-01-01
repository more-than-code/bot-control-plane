// What an approval changes, writes and starts (docs/spec-approval-effects.md): every approve page but the setup page.
import assert from 'node:assert/strict';
import { afterEach, describe, test } from 'node:test';
import type { ApprovalEffect } from '@more-than-code/product-kit-web/approval';
import { render } from 'svelte/server';
import { actImpact, appEffects, copyEffects, databaseEffects, fileEffects, githubEffects, hostEffects, moveEffects, removalEffects, requestStory, restoreEffects, sqlChangeEffects, sqlEffects, unlockEffects, valueEffects, type Act } from '../src/lib/approval-pages.ts';
import type { ConnectRequest } from '../src/lib/connect-request.ts';
import type { CopyRequest } from '../src/lib/copy-request.ts';
import type { DatabaseRequest } from '../src/lib/database-request.ts';
import { i18n } from '../src/lib/i18n.ts';
import CopyPage from '../src/routes/copy/[id]/+page.svelte';
import { inFull, SHELL } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const lit = (act: Act) => {
	const { severity, touches } = actImpact(act);
	return [severity, Object.entries(touches).filter(([, on]) => on).map(([touch]) => touch).join()];
};
const head = (effects: ApprovalEffect[]) => effects.map((effect) => effect.headline);
const said = (effects: ApprovalEffect[]) => effects.map((effect) => `${effect.headline} ${effect.detail}`).join(' | ');
const text = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim();

const AT = '2026-12-27T21:00:00Z';
const copy: CopyRequest = {
	state: 'pending', org_name: 'Acme', reason: 'So the worker can start', expires_at: AT,
	from: { project_id: 'p2', project_name: 'Forge', set: 'a' }, to: { project_id: 'p1', project_name: 'Lab', set: 'b' },
	keys: [{ from: 'K', to: 'K', state: 'proposed', can_copy: true, why: null }, { from: 'L', to: 'L', state: 'proposed', can_copy: true, why: null }]
};
const database = (over: Partial<DatabaseRequest> = {}, settings: Partial<DatabaseRequest['settings']> = {}): DatabaseRequest => ({
	assistant: false, state: 'pending', project_id: 'p1', project_name: 'Lab', org_name: 'Acme', host_name: 'us1', current_host_name: '', name: 'shop',
	settings: { host_id: 'h', url_ref: 'db.URL', read_url_ref: '', network: 'project', networks: [], schemas: ['public'], schedule: { every: 'hourly', at: '', day: '' }, keep: { hourly_days: 2, daily_days: 31 }, test: 'weekly', ...settings },
	current: null, missing: [], needs_passkey: false, reason: '', expires_at: AT, ...over
});

test('each act has the level and the touches of the approved table', () => {
	const table: Record<Act, [string, string]> = {
		value: ['medium', 'secrets'], plain: ['medium', ''], file: ['medium', 'secrets'], github: ['medium', 'secrets'], copy: ['medium', 'secrets'],
		database: ['medium', 'programs,data'], restore: ['high', 'programs,data'], rehearsal: ['medium', 'programs,data'], move: ['high', 'programs,data'], unlock: ['medium', 'access'],
		removal: ['high', 'access'], host: ['medium', 'access'], app: ['medium', 'access'], sql: ['medium', 'data'], sqlchange: ['high', 'data'],
		ssh: ['high', 'access,host_files,programs,secrets,data'], command: ['high', 'access,host_files,programs,secrets,data'], volume: ['high', 'programs,data'], volumetry: ['medium', 'data'], storage: ['medium', 'secrets,data'],
		logs: ['high', 'programs,data'], logsoff: ['low', ''], alerts: ['low', ''], alertsoff: ['medium', '']
	};
	for (const [act, expected] of Object.entries(table)) {
		assert.deepEqual(lit(act as Act), expected, act);
		assert.equal(Object.keys(actImpact(act as Act).touches).length, 5, `${act}: the whole strip`);
	}
});

describe('the four rows', () => {
	test('a value, a file, a login and a copy change records only', () => {
		const login = { project_name: 'Lab', current_login: null } as ConnectRequest;
		const value = { key: 'K', replace: false, plain: false, set: 'app' };
		for (const effects of [valueEffects(value), valueEffects({ ...value, plain: true }), fileEffects('a.conf', true), githubEffects(login), copyEffects(copy, 2)]) {
			assert.deepEqual(effects.map((effect) => effect.key), ['changes', 'writes', 'starts', 'lasts']);
			assert.deepEqual([effects[1].headline, effects[2].headline], [null, null]);
			for (const effect of effects) assert.ok(effect.detail, `${effect.key} says a sentence, for Nothing too`);
		}
		assert.match(said(valueEffects({ ...value, replace: true })), /is replaced K, stored encrypted\. The old value cannot be recovered\./);
		// api-v1 v1.128: a plain value is never said to be encrypted, and an entry's own is changed in the entry.
		assert.match(said(valueEffects({ ...value, plain: true })), /^One new plain value K, saved as readable text, not encrypted\..*in the project's Settings\.$/);
		assert.match(said(valueEffects({ ...value, plain: true, replace: true, set: '' })), /^One plain value is replaced .*The old value cannot be recovered\..*in the entry's Edit form\.$/);
		assert.match(said(fileEffects('a.conf', false)), /a\.conf, stored as a plain file, not encrypted\./);
		assert.match(said(githubEffects({ ...login, current_login: { source: 'github', username: 'octo' } })), /^The GitHub login is replaced/);
	});

	test('the count follows the ticks, and nothing ticked says so', () => {
		assert.equal(copyEffects(copy, 1)[0].headline, '1 value is copied');
		assert.equal(removalEffects(2)[0].headline, '2 hosts are removed');
		assert.equal(hostEffects(3, 'Acme', [])[0].headline, '3 hosts join “Acme”');
		for (const effects of [copyEffects(copy, 0), removalEffects(0), hostEffects(0, 'Acme', [])]) assert.deepEqual([effects[0].headline, effects[0].detail], [null, 'Nothing is ticked.']);
	});

	test('backups say when they run, and what is deleted sooner', () => {
		assert.match(said(databaseEffects(database())), /One database with backups shop, .* The backup program: Every hour It runs on us1 .* tests that a copy can be restored/);
		assert.doesNotMatch(said(databaseEffects(database({}, { test: 'off' }))), /restored/);
		const off = databaseEffects(database({}, { schedule: { every: 'off', at: '', day: '' } }));
		assert.deepEqual([off[2].headline, off[2].detail], [null, 'No backup starts by itself.']);
		assert.match(off[0].detail ?? '', /The schedule is off, so a backup runs only when someone starts it\./);
		assert.match(said(databaseEffects(database({ needs_passkey: true, host_name: '' }))), /Older copies are deleted sooner, and cannot be recovered\..* It runs on the host /);
	});

	test('a restore, a move and a rehearsal say what is replaced and what stops', () => {
		assert.deepEqual(head(restoreEffects('shop')).slice(1), ['The data in shop is replaced', 'The services you tick stop, then the restore runs', 'For good']);
		const names = { from: 'old', name: 'new' };
		assert.match(said(moveEffects(true, names)), /new takes the data of old .* The services you tick stop, .* stay stopped until you deploy them with new/);
		assert.match(said(moveEffects(false, names)), /new takes the data of old .* No service stops\..* The copy stays in new\./);
	});

	test('an unlock says what the app may do, and for how long', () => {
		const effects = unlockEffects({ project_name: 'Lab', minutes: 30, client: { name: 'Claude', connected_at: '', last_used_at: null, new: false } });
		assert.deepEqual(head(effects), ['“Claude” can change “Lab”', null, null, '30 minutes']);
		assert.match(said(effects), /deploy, restart, stop and edit in this project without asking again\..*Then the project is locked again\./);
	});

	test('reading a database says what it covers, that nothing changes, and for how long', () => {
		const effects = sqlEffects({ database: 'shop', minutes: 30, client: { name: 'Claude', connected_at: '', last_used_at: null, new: false } });
		assert.deepEqual(head(effects), ['“Claude” can read shop', null, null, '30 minutes']);
		assert.match(said(effects), /every table this login can read.*cannot change data/);
	});

	test('a proposed change says that it runs, that data changes and that nobody can undo it', () => {
		const effects = sqlChangeEffects({ database: 'shop' });
		assert.deepEqual(head(effects), ['One run in the SQL history', 'The data in shop can change', 'The statements run once', 'For good']);
		assert.match(said(effects), /not the rows.*All statements are kept, or none.*cannot undo it/);
	});

	test('a new host says who gets access; an app acts as the person', () => {
		assert.match(said(hostEffects(1, null, [])), /^1 host joins the organization you choose No project gets access\./);
		assert.match(said(hostEffects(1, 'Acme', [{ name: 'Lab', level: 'deploy' }])), /“Lab” gets Deploy access: its deploys, with their secrets, can go there when the host allows it\./);
		assert.match(said(hostEffects(1, 'Acme', [{ name: 'Lab', level: 'metrics' }])), /“Lab” gets Metrics access/);
		// api-v1 v1.146: several projects are all named, grouped by what they may do.
		const several = [{ name: 'Lab', level: 'deploy' }, { name: 'Shop', level: 'metrics' }, { name: 'Blog', level: 'deploy' }] as const;
		assert.match(
			said(hostEffects(1, 'Acme', [...several])),
			/Projects “Lab”, “Blog” get Deploy access: their deploys, with their secrets, can go there when the host allows it\. Project “Shop” gets Metrics access: it can see charts and processes, and run nothing\./
		);
		assert.match(said(appEffects('Claude')), /^“Claude” can act as you With your project roles, it can deploy, restart and stop services\./);
	});
});

describe('the whole story', () => {
	afterEach(() => i18n.setLocale('en'));

	test('it keeps its order through the answer, and only the note is the agent’s', () => {
		const story = (status: Parameters<typeof requestStory>[0]) => requestStory(status, '2 values copied', 'x', ' why ');
		assert.deepEqual([story('pending').act, story('pending').claim], ['2 values copied', 'why']);
		assert.equal(story('approved').act, 'You approved: 2 values copied');
		assert.equal(story('declined').act, 'Nothing changed');
		assert.equal(requestStory('pending', 'a', null, '  ').claim, null);
	});

	const page = (data: object, form: object | null = null) => {
		setPageUrl('http://console.example/copy/x');
		return render(CopyPage as never, { props: { data: { ...SHELL, view: 'form', request: copy, message: null, ...data }, form } as never }).body;
	};

	test('a copy page: level, who, touches, story, rows, note, then the button that names the act', () => {
		const html = inFull(() => page({}));
		const at = ['approval-level', 'approval-who', 'approval-touches', 'approval-story', 'approval-effects', 'approval-claim'].map((slot) => html.indexOf(`data-slot="${slot}`));
		assert.ok(at.every((place, index) => place > (at[index - 1] ?? 0)), at.join());
		assert.match(text(html), /Copy 2 values Decline/);
	});

	test('after the answer only the story stays, in its new state', () => {
		for (const [html, words] of [
			[page({}, { copied: 2 }), /You approved: 2 values copied/],
			[page({}, { declined: true }), /Nothing changed/],
			[page({ view: 'expired', request: { ...copy, state: 'expired' } }), /Nothing changed/]
		] as const) {
			assert.match(text(html), words);
			assert.equal(html.includes('approval-level'), false);
			assert.equal(html.includes('approval-effects'), false);
		}
	});
});
