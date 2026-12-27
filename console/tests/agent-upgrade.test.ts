import { readFileSync } from 'node:fs';
import assert from 'node:assert/strict';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import {
	agentUpdateTooltip,
	upgradeLine,
	upgradeNotStartedText,
	upgradeOffer,
	upgradeOutcomeText,
	upgradePollNext,
	upgradeReasonText,
	upgradeWentWrong,
	UPGRADE_CLOCK_SLACK_MS,
	UPGRADE_POLL_LIMIT_MS,
	UPGRADE_START_WAIT_MS
} from '../src/lib/agent-upgrade.ts';
import type { Host } from '../src/lib/api-types.ts';
import { parseAgentUpgrade, parseHost } from '../src/lib/shape.ts';
import OverviewTab from '../src/routes/hosts/[id]/OverviewTab.svelte';
import AgentVersion from '../src/lib/components/AgentVersion.svelte';
import { readNewestUpgrade, requestAgentUpgrade } from '../src/lib/actions/agent-upgrade.ts';
import { browserEvent } from '../src/lib/browser-event.ts';
import { envelope, installFetch, USER } from './harness.ts';

// api-v1 v1.48: agent upgrades from the console.

const HOST_ID = '5bdc639e-8430-4c0c-b2b2-031b56272c15';
const ROW = {
	id: '35749389-eb52-4e3a-9e82-2cf8807dbd8c',
	from: '0.2.14',
	to: '0.2.15',
	state: 'rolled_back',
	reason: 'not_reconnected',
	started_by: { id: 'adb6799a-a992-4565-acc0-1791697f4dfe', name: 'Joe' },
	started_at: '2026-11-23T10:00:00Z',
	finished_at: '2026-11-23T10:03:00Z'
};

const base = {
	id: HOST_ID,
	name: 'pi3',
	status: 'online' as const,
	agent_version: '0.2.14',
	latest_agent_version: '0.2.15',
	update_available: true,
	revoked_at: null
};

describe('upgrade offer and words', () => {
	test('the badge offers Upgrade only to org admins on an opted-in host with an update', () => {
		assert.equal(upgradeOffer({ ...base, agent_upgrade_allowed: true, agent_upgrade: null }, true), 'upgrade');
		assert.equal(upgradeOffer({ ...base, agent_upgrade_allowed: false }, true), 'opt-in');
		assert.equal(upgradeOffer({ ...base, agent_upgrade_allowed: true }, false), 'view');
		// An offline or asleep host: the API answers host_offline, so no button (DD i5fm).
		assert.equal(upgradeOffer({ ...base, status: 'offline', agent_upgrade_allowed: true }, true), 'offline');
		assert.equal(upgradeOffer({ ...base, status: 'asleep', agent_upgrade_allowed: true }, true), 'offline');
		assert.equal(upgradeOffer({ ...base, status: 'offline', agent_upgrade_allowed: false }, true), 'opt-in');
		assert.equal(upgradeOffer({ ...base, update_available: false, agent_upgrade_allowed: true }, true), 'none');
		assert.equal(upgradeOffer({ ...base, revoked_at: '2026-11-23T00:00:00Z', agent_upgrade_allowed: true }, true), 'none');
		const running = parseAgentUpgrade({ ...ROW, state: 'running', reason: null, finished_at: null });
		assert.equal(upgradeOffer({ ...base, agent_upgrade_allowed: true, agent_upgrade: running }, false), 'running');
	});

	test('tooltips: how to opt in, what Upgrade does, who can upgrade', () => {
		assert.match(agentUpdateTooltip('0.2.15', 'opt-in'), /agent_upgrade = true.*runner\.toml.*0\.2\.15 or later/);
		assert.match(agentUpdateTooltip('0.2.15', 'upgrade'), /puts the old agent back by itself/);
		assert.match(agentUpdateTooltip('0.2.15', 'view'), /owner or admin/);
		assert.match(agentUpdateTooltip('0.2.15', 'offline'), /host is offline/);
	});

	test('states and reasons in plain words', () => {
		const row = parseAgentUpgrade(ROW)!;
		assert.equal(upgradeLine(row), '0.2.14 → 0.2.15: rolled back (the new agent did not connect)');
		assert.match(upgradeOutcomeText(row), /rolled back: the new agent did not connect\. The previous agent is running\./);
		assert.equal(upgradeOutcomeText({ ...row, state: 'succeeded', reason: null }), 'bot-agent 0.2.15 is running.');
		assert.match(upgradeOutcomeText({ ...row, state: 'unknown', reason: null }), /did not report back/);
		assert.equal(upgradeReasonText('some_new_token'), 'some new token');
		assert.equal(upgradeReasonText(null), null);
	});

	test('the poll follows the started upgrade while it is open, up to the limit', () => {
		const target = { upgradeId: ROW.id, clickedMs: 0 };
		const row = { id: ROW.id, started_at: ROW.started_at };
		assert.equal(upgradePollNext({ ...row, state: 'running' }, target, 0, 1000), 'wait');
		assert.equal(upgradePollNext(null, target, 0, 1000), 'wait');
		assert.equal(upgradePollNext({ ...row, state: 'succeeded' }, target, 0, 1000), 'done');
		assert.equal(upgradePollNext({ ...row, state: 'running' }, target, 0, UPGRADE_POLL_LIMIT_MS), 'done');
	});

	test('an older upgrade is never shown as this one; with none, the upgrade did not start (DD i5fm)', () => {
		const clickedMs = Date.parse('2026-12-11T02:00:00Z');
		const older = { id: ROW.id, state: 'rolled_back' as const, started_at: ROW.started_at };
		const byTime = { upgradeId: null, clickedMs };
		// No upgrade history, or only an older row: wait, then say it did not start.
		assert.equal(upgradePollNext(null, byTime, clickedMs, clickedMs + 5_000), 'wait');
		assert.equal(upgradePollNext(older, byTime, clickedMs, clickedMs + 5_000), 'wait');
		assert.equal(upgradePollNext(null, byTime, clickedMs, clickedMs + UPGRADE_START_WAIT_MS), 'not-started');
		assert.equal(upgradePollNext(older, byTime, clickedMs, clickedMs + UPGRADE_START_WAIT_MS), 'not-started');
		// Followed by id (the API accepted it, or the page loaded with it running): the row exists, so a failed read or
		// another row keeps polling up to the limit and never says it did not start (review of PR 123).
		const byId = { upgradeId: ROW.id, clickedMs };
		const other = { id: '0f6f8a7e-1111-4c0c-b2b2-031b56272c15', state: 'succeeded' as const, started_at: '2026-12-11T02:00:01Z' };
		assert.equal(upgradePollNext(null, byId, clickedMs, clickedMs + UPGRADE_START_WAIT_MS + 1_000), 'wait');
		assert.equal(upgradePollNext(other, byId, clickedMs, clickedMs + UPGRADE_START_WAIT_MS + 1_000), 'wait');
		assert.equal(upgradePollNext(null, byId, clickedMs, clickedMs + UPGRADE_POLL_LIMIT_MS), 'done');
		// Followed by time (the host did not answer): a row started after the click, within the clock slack, counts.
		const slack = new Date(clickedMs - UPGRADE_CLOCK_SLACK_MS + 1_000).toISOString();
		assert.equal(upgradePollNext({ ...other, state: 'running', started_at: slack }, byTime, clickedMs, clickedMs + 5_000), 'wait');
		assert.equal(upgradePollNext({ ...other, started_at: slack }, byTime, clickedMs, clickedMs + 5_000), 'done');
		assert.equal(upgradeNotStartedText('pi3'), 'The upgrade did not start. Check that pi3 is online and try again.');
	});
});

describe('shape', () => {
	test('parseAgentUpgrade keeps the row and drops an odd reason; a bad row is null', () => {
		assert.deepEqual(parseAgentUpgrade(ROW)?.started_by, { id: ROW.started_by.id, name: 'Joe' });
		assert.equal(parseAgentUpgrade({ ...ROW, reason: '<b>x</b>' })?.reason, null);
		assert.equal(parseAgentUpgrade({ ...ROW, state: 'done' }), null);
		assert.equal(parseAgentUpgrade({ ...ROW, to: 'latest' }), null);
		assert.equal(parseAgentUpgrade({ ...ROW, id: 'x' }), null);
		assert.equal(parseAgentUpgrade(null), null);
	});

	test('parseHost reads agent_upgrade_allowed and agent_upgrade as hints', () => {
		const raw = {
			id: HOST_ID,
			org_id: null,
			name: 'pi3',
			node_type: 'pi',
			os: 'linux',
			arch: 'arm64',
			always_on: true,
			agent_version: '0.2.14',
			status: 'online',
			last_seen_at: null,
			enrolled_at: '2026-11-01T00:00:00Z',
			revoked_at: null,
			access_level: null,
			programs: null
		};
		const set = parseHost({ ...raw, agent_upgrade_allowed: true, agent_upgrade: ROW });
		assert.equal(set?.agent_upgrade_allowed, true);
		assert.equal(set?.agent_upgrade?.state, 'rolled_back');
		const old = parseHost(raw);
		assert.equal(old?.agent_upgrade_allowed, false);
		assert.equal(old?.agent_upgrade, null);
		const odd = parseHost({ ...raw, agent_upgrade_allowed: 'yes', agent_upgrade: { state: 'x' } });
		assert.equal(odd?.id, HOST_ID);
		assert.equal(odd?.agent_upgrade_allowed, false);
		assert.equal(odd?.agent_upgrade, null);
	});
});

describe('AgentVersion', () => {
	test('Upgrade for an org admin on an opted-in host; the opt-in tooltip otherwise; a running note', () => {
		const up = render(AgentVersion, { props: { host: { ...base, agent_upgrade_allowed: true }, canUpgrade: true } }).body;
		assert.equal(up.includes('Upgrade'), true);
		assert.equal(up.includes(agentUpdateTooltip('0.2.15', 'upgrade')), true);
		const optIn = render(AgentVersion, { props: { host: { ...base, agent_upgrade_allowed: false }, canUpgrade: true } }).body;
		assert.equal(optIn.includes(agentUpdateTooltip('0.2.15', 'opt-in')), true);
		assert.equal(/>\s*Upgrade\s*</.test(optIn), false);
		const offline = render(AgentVersion, { props: { host: { ...base, status: 'offline', agent_upgrade_allowed: true }, canUpgrade: true } }).body;
		assert.equal(offline.includes(agentUpdateTooltip('0.2.15', 'offline')), true);
		assert.equal(/>\s*Upgrade\s*</.test(offline), false);
		const viewer = render(AgentVersion, { props: { host: { ...base, agent_upgrade_allowed: true } } }).body;
		assert.equal(/>\s*Upgrade\s*</.test(viewer), false);
		const running = parseAgentUpgrade({ ...ROW, state: 'running', reason: null, finished_at: null });
		const busy = render(AgentVersion, { props: { host: { ...base, agent_upgrade_allowed: true, agent_upgrade: running }, canUpgrade: true } }).body;
		assert.equal(busy.includes('Upgrading to 0.2.15'), true);
		assert.equal(/>\s*Upgrade\s*</.test(busy), false);
	});
});

describe('agent upgrade in the browser (spec-console-embedded §9 PR 7a)', () => {
	const PAGE = `http://console.example/hosts/${HOST_ID}`;
	function event() {
		return browserEvent({ url: new URL(PAGE), params: { id: HOST_ID }, data: { user: { id: USER.id, name: USER.name, avatarUrl: null } } });
	}

	test('start: POST /v1/hosts/{id}/agent-upgrade with the version and the CSRF header, then follow', async () => {
		const calls = installFetch(() => envelope({ upgrade_id: ROW.id, state: 'running' }, 202));
		assert.deepEqual(await requestAgentUpgrade(event(), HOST_ID, '0.2.15'), { follow: true, upgradeId: ROW.id });
		assert.equal(calls.length, 1);
		assert.equal(calls[0].method, 'POST');
		assert.equal(calls[0].url.href, `http://console.example/v1/hosts/${HOST_ID}/agent-upgrade`);
		assert.equal(calls[0].body, '{"version":"0.2.15"}');
		assert.equal(calls[0].headers.get('x-deploybot-console'), '1');
	});

	test('start: a malformed version never calls the API', async () => {
		const calls = installFetch(() => envelope({}));
		assert.deepEqual(await requestAgentUpgrade(event(), HOST_ID, 'latest'), { follow: false, message: 'The upgrade could not start.' });
		assert.equal(calls.length, 0);
	});

	test('start: an API refusal keeps its message; a 503 (host did not answer) is followed', async () => {
		installFetch(() => envelope({ reason: 'busy' }, 409, 'conflict', 'the host is busy with another change; try again in a minute'));
		assert.deepEqual(await requestAgentUpgrade(event(), HOST_ID, '0.2.15'), {
			follow: false,
			message: 'the host is busy with another change; try again in a minute'
		});
		installFetch(() => envelope(null, 503, 'unavailable', 'the host did not answer'));
		assert.deepEqual(await requestAgentUpgrade(event(), HOST_ID, '0.2.15'), { follow: true, upgradeId: null });
	});

	test('start: host_offline (also a 503) and a console timeout keep their message and start no poll (DD i5fm)', async () => {
		installFetch(() => envelope(null, 503, 'host_offline', 'pi3 is offline'));
		assert.deepEqual(await requestAgentUpgrade(event(), HOST_ID, '0.2.15'), { follow: false, message: 'pi3 is offline' });
		installFetch(() => {
			throw Object.assign(new Error('timed out'), { name: 'TimeoutError' });
		});
		assert.deepEqual(await requestAgentUpgrade(event(), HOST_ID, '0.2.15'), { follow: false, message: 'The API did not respond in time.' });
	});

	test('start: signed out goes to sign-in and back to the host page', async () => {
		installFetch(() => envelope(null, 401, 'unauthorized', 'sign in'));
		const answer = await requestAgentUpgrade(event(), HOST_ID, '0.2.15');
		assert.deepEqual(answer, { signin: `/signin?next=${encodeURIComponent(`/hosts/${HOST_ID}`)}` });
	});

	test('poll: the newest parsed row from GET /v1/hosts/{id}/agent-upgrades; null on any failure', async () => {
		const calls = installFetch(() => envelope({ items: [{ state: 'bad' }, ROW] }));
		const row = await readNewestUpgrade(event(), HOST_ID);
		assert.equal(row?.id, ROW.id);
		assert.equal(calls[0].url.pathname, `/v1/hosts/${HOST_ID}/agent-upgrades`);
		installFetch(() => envelope(null, 500, 'internal', 'boom'));
		assert.equal(await readNewestUpgrade(event(), HOST_ID), null);
		installFetch(() => envelope(null, 401, 'unauthorized', 'sign in'));
		assert.equal(await readNewestUpgrade(event(), HOST_ID), null);
	});

	test('the button calls the API through the shared code, not a console route', () => {
		const source = readFileSync('src/lib/components/AgentUpgradeButton.svelte', 'utf8');
		assert.match(source, /requestAgentUpgrade\(apiEvent\(\), hostId, latest\)/);
		assert.match(source, /readNewestUpgrade\(apiEvent\(\), hostId\)/);
		assert.equal(source.includes('fetch('), false);
	});
});

test('a succeeded upgrade is told in a toast before the reload drops the button (DD k6fw)', () => {
	const button = readFileSync(new URL('../src/lib/components/AgentUpgradeButton.svelte', import.meta.url), 'utf8');
	const poll = button.slice(button.indexOf('async function poll()'), button.indexOf('function startPolling'));
	assert.ok(poll.indexOf('toastAgentUpgraded(hostName, upgradeOutcomeText(outcome))') >= 0);
	assert.ok(poll.indexOf('toastAgentUpgraded(') < poll.indexOf('await invalidateAll()'), 'the toast fires before the reload');
	assert.match(poll, /if \(outcome\?\.state === 'succeeded'\) toastAgentUpgraded/);
});

test("the bell's agent_upgrade link has a target on the host Overview (DD 9cca)", () => {
	const overview = readFileSync(new URL('../src/routes/hosts/[id]/OverviewTab.svelte', import.meta.url), 'utf8');
	const problems = readFileSync(new URL('../../api/internal/api/problems.go', import.meta.url), 'utf8');
	assert.match(problems, /"#agent-upgrade"/, 'the API still links #agent-upgrade');
	// The Agent row carries the id, and a scroll margin so the sticky phone header does not cover it.
	assert.match(overview, /<div id="agent-upgrade" class="scroll-mt-16"><dt class="text-muted-foreground text-sm">\{t\('hpage_agent'\)\}<\/dt>/);
});

describe('the Agent upgrades list on the host Overview (DD 6hl9)', () => {
	const host: Host = {
		...base, org_id: HOST_ID, node_type: 'pi', os: 'linux', arch: 'arm64', always_on: true, last_seen_at: null,
		enrolled_at: '2026-11-01T00:00:00Z', access_level: 'deploy', access: null, programs: null
	};
	const overview = (props: object) =>
		render(OverviewTab, { props: { host, range: '1h', metrics: [], snapshot: null, ...props } }).body;
	const fold = (html: string) => html.match(/<details[^>]*data-agent-upgrades[^>]*>/)?.[0] ?? '';

	test('is folded, and starts open only when the newest upgrade went wrong', () => {
		const wrong = parseAgentUpgrade(ROW)!;
		const good = { ...wrong, id: '35749389-eb52-4e3a-9e82-2cf8807dbd8d', state: 'succeeded' as const, reason: null };
		const closed = overview({ upgrades: [good, wrong] });
		assert.ok(fold(closed));
		assert.doesNotMatch(fold(closed), /\sopen/);
		assert.match(closed, /0\.2\.14 → 0\.2\.15/);
		assert.match(fold(overview({ upgrades: [wrong, good] })), /\sopen/);
		assert.deepEqual(
			(['started', 'running', 'succeeded', 'failed', 'rolled_back', 'unknown'] as const).filter(upgradeWentWrong),
			['failed', 'rolled_back', 'unknown']
		);
	});

	test('a failed read shows its message, and no upgrades show nothing', () => {
		const failed = overview({ upgradesMessage: 'The upgrades could not be read.' });
		assert.match(failed, /The upgrades could not be read\./);
		assert.equal(fold(failed), '');
		assert.equal(fold(overview({})), '');
	});
});
