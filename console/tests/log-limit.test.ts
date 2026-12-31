// "Delete old logs" on a project's Settings (api-v1 v1.153): the API's answer, an MCP link, the card and the bell.
import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import type { ImageOutcome, Notification, Project } from '../src/lib/api-types.ts';
import { bellIcon } from '../src/lib/bell-rows.ts';
import StatusBadge from '../src/lib/components/StatusBadge.svelte';
import { logDays, logFailure, logLimitFromUrl, parseLogLimit, type LogLimitState } from '../src/lib/log-limit.ts';
import { problemKindOf } from '../src/lib/notifications.ts';
import { isImageOutcome } from '../src/lib/shape.ts';
import LogLimitCard from '../src/routes/projects/[id]/LogLimitCard.svelte';
import { PROJECT } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const HOST = '00000000-0000-4000-8000-0000000000e1';
const LIMIT = { days: 30, hour: 4, tz: 'Pacific/Auckland' };
const state = (more: object = {}) => ({ state: 'holds', since: '2026-12-01T00:00:00Z', checked_at: '2026-12-31T00:00:00Z', entry: '', reason: '', ...more });
const answer = (more: object = {}) => ({ log_limit: LIMIT, deploy_days: 30, next_check: '2027-01-01T15:00:00Z', hosts: [], ...more });
const host = (n: number, name: string, more: object = {}, web: object | null = null) => ({ host_id: HOST.replace('e1', `e${n}`), name, ...state(more), web });

const words = (html: string) => html.replace(/<!--[\s\S]*?-->/g, '').replace(/<(?:"[^"]*"|[^">])+>/g, ' ').replace(/\s+/g, ' ').trim();
function card(raw: object | null, search = '') {
	setPageUrl(`http://console.example/projects/${PROJECT.id}?tab=settings${search}`);
	return render(LogLimitCard, { props: { project: PROJECT as unknown as Project, view: raw && parseLogLimit(raw) } }).body;
}

test('the answer is read whole, or not at all', () => {
	assert.deepEqual(parseLogLimit(answer())?.log_limit, LIMIT);
	assert.equal(parseLogLimit(answer({ log_limit: null }))?.log_limit, null);
	for (const odd of [null, {}, answer({ log_limit: { ...LIMIT, days: 6 } }), answer({ log_limit: { ...LIMIT, hour: 24 } }), answer({ deploy_days: 0 }), answer({ hosts: null })]) assert.equal(parseLogLimit(odd), null);
	// A state of a later API leaves that host out, not the page.
	assert.deepEqual(parseLogLimit(answer({ hosts: [host(1, 'a', { state: 'later' }), host(2, 'b')] }))?.hosts.map((one) => one.name), ['b']);
	assert.deepEqual(['7', ' 365 ', '6', '366', '3.5', '', '1e2'].map(logDays), [7, 365, null, null, null, null, null]);
});

test('a link fills in the days and the hour, or no limit', () => {
	const read = (query: string, limit: typeof LIMIT | null = LIMIT) => logLimitFromUrl(new URLSearchParams(query), limit);
	assert.deepEqual(read(''), { draft: null, bad: false });
	assert.deepEqual(read('log.days=60'), { draft: { on: true, days: '60', hour: '4' }, bad: false });
	assert.deepEqual(read('log.days=60&log.hour=0', null), { draft: { on: true, days: '60', hour: '0' }, bad: false });
	assert.deepEqual(read('log.days=60', null).draft?.hour, '3');
	assert.equal(read('log.days=off').draft?.on, false);
	for (const bad of ['log.days=6', 'log.days=x', 'log.hour=3', 'log.days=30&log.hour=24', 'log.days=30&log.days=40', 'log.days=off&log.hour=3']) assert.deepEqual(read(bad), { draft: null, bad: true }, bad);
});

describe('the card', () => {
	test('off: the switch, what stays, and nothing about hosts', () => {
		const html = card(answer({ log_limit: null, next_check: null }));
		assert.match(html, /aria-checked="false"/);
		assert.doesNotMatch(html, /log-limit-days|log-limit-hosts/);
		assert.match(words(html), /saved with each deploy are deleted after 30 days, also without this limit.*Not covered: .*backups/);
		assert.match(html, /<button[^>]*type="submit"[^>]*disabled/, 'nothing to save');
	});

	test('on: the days, the pause in the zone it was set in, and each host', () => {
		const html = card(
			answer({
				hosts: [
					host(1, 'us1', {}, state({ state: 'waiting', since: null })),
					host(2, 'pi1', { state: 'upgrade', since: null }),
					host(3, 'pi2', { state: 'failed', since: null, entry: 'api', reason: 'down' }),
					host(4, 'pi3', { state: 'stale', since: null })
				]
			})
		);
		const said = words(html);
		assert.match(html, /id="log-limit-days"[^>]*/);
		assert.match(said, /in this hour \(Pacific\/Auckland\).*pauses for a few seconds/);
		assert.match(said, /us1 Holds since .*Web server First check: .*pi1 Upgrade needed .*pi2 Not deleted api could not be started again and may be down.*pi3 Not checked No check since /);
		assert.match(said, /shortest limit among them/);
		assert.match(html, new RegExp(`href="/hosts/${HOST}"`));
	});

	test('a link shows what it changes and can be saved; a bad one says so', () => {
		const html = card(answer(), '&log.days=60&log.hour=4');
		assert.match(words(html), /A link filled in this change: Deleted after 30 days, pause at 04:00 → Deleted after 60 days, pause at 04:00\. Nothing is saved/);
		assert.doesNotMatch(html, /<button[^>]*type="submit"[^>]*disabled/);
		assert.match(words(card(answer(), '&log.days=60&log.days=61')), /were not valid/);
		assert.doesNotMatch(card(answer(), '&log.days=30&log.hour=4'), /data-log-limit-link/, 'nothing changes');
	});

	test('a failed read says so and offers nothing to save', () => {
		const html = card(null);
		assert.match(words(html), /could not be loaded/);
		assert.doesNotMatch(html, /<form/);
	});
});

test('every failure has its words, and the web server is named', () => {
	const failed = (reason: string) => parseLogLimit(answer({ hosts: [host(1, 'a', { state: 'failed', entry: 'api', reason })] }))!.hosts[0] as LogLimitState;
	const said = ['unhealthy', 'down', 'busy', 'refused', 'failed'].map((reason) => logFailure(failed(reason), false));
	assert.equal(new Set(said).size, 5);
	for (const one of said) assert.match(one, /\bapi\b/);
	assert.match(logFailure(failed('busy'), true), /^Web server was busy/);
	assert.equal(logFailure(failed('later'), false), said[4]);
});

test('the bell and the history know it', () => {
	const item = (href: string) => ({ key: 'problem:x', kind: 'problem', title: 't', detail: 'd', at: '2026-12-31T00:00:00Z', read: false, href }) as Notification;
	for (const href of [`/projects/${PROJECT.id}?tab=settings#log-limit`, `/hosts/${HOST}?tab=policy#edge`]) {
		assert.equal(problemKindOf(item(href)), 'log_limit');
		assert.ok(bellIcon(item(href)));
	}
	assert.equal(problemKindOf(item(`/hosts/${HOST}`)), 'host_offline');
	for (const [status, said] of [['auto_log_limit', 'Old logs deleted'], ['auto_log_limit_failed', 'Old logs not deleted']] as [ImageOutcome, string][]) {
		assert.ok(isImageOutcome(status));
		assert.match(render(StatusBadge, { props: { status } }).body, new RegExp(said));
	}
});
