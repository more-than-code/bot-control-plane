// AI agents' SSH access over the relay (api-v1 v1.135, docs/spec-ssh-relay.md): the session page and its monitor, the
// host's tab, the hosts list and the relay's setup.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import { OutputGone } from '@more-than-code/product-kit-web/live-output';
import { sshEffects } from '../src/lib/approval-pages.ts';
import { sshWho } from '../src/lib/approval-who.ts';
import { readSessionLog, sessionOutput } from '../src/lib/host-session-output.ts';
import { fingerprintOf, hostBlock, parseRelaySetup, passkeysOf, relayBody, relayChanges, relayFile, scriptSource, startScript } from '../src/lib/relay-setup.ts';
import { parseHost } from '../src/lib/shape.ts';
import { approvalFrom, approvalIsFor, approvalLink, parseSessionPage, parseSshAccess, relayNeedsFile, sessionWhy, turnOnIsFor } from '../src/lib/ssh-access.ts';
import SessionPage from '../src/routes/host-session/[id]/+page.svelte';
import SshAccessTab from '../src/routes/hosts/[id]/SshAccessTab.svelte';
import SshOpenNotice from '../src/routes/hosts/[id]/SshOpenNotice.svelte';
import RelayPage from '../src/routes/orgs/[id]/relay/+page.svelte';
import { checkCompact, ORG, SHELL } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const AT = '2026-12-29T08:00:00Z';
const HOST = '22222222-3333-4444-8555-666666666666';
const SESSION = '77777777-7777-4777-8777-777777777777';
const KEY = `ssh-ed25519 ${'A'.repeat(68)}`;
const relay = { state: 'awake', last_seen_at: AT, url: 'https://console.cloud.google.com/compute/instances?project=demo-project' };
const session = {
	request_id: 'x', session_id: SESSION, host_id: HOST, host_name: 'web-1', state: 'pending', failure: '', code: 'ABCD-EFGH', reason: 'The disk is full', minutes: 20,
	created_at: AT, expires_at: AT, opened_at: null, ends_at: null, ended_at: null, end_reason: '', seconds_left: 0
};
const answer = {
	...session, commands: [], since: AT, now: AT, away_until: null, more: false, org_id: ORG.id, org_name: 'Home Lab', address: '203.0.113.7:22', blocked: '', relay, approve_at: 'https://approve.example.com',
	projects: [{ id: HOST, name: 'Lab', protected: true }], client: { name: 'Claude', connected_at: AT, last_used_at: null, new: true }
};
const draw = (component: unknown, props: object, path = `/host-session/${SESSION}`) => {
	setPageUrl(`http://console.example${path}`);
	return render(component as never, { props: props as never }).body;
};
const page = (over: object = {}) => {
	const parsed = parseSessionPage({ ...answer, ...over });
	assert.ok(parsed);
	return draw(SessionPage, { data: { ...SHELL, view: 'ok', message: null, session: parsed } });
};

describe('the session page', () => {
	test('it opens compact: how serious, what it touches, the protected project, the code', () => {
		checkCompact('ssh', () => page(), [/High/, /Full control of a host/, /Anything on web-1 can change/, /“Lab” \(protected\)/, /ABCD-EFGH/, /less than a day ago/, /Review and approve/, /Decline/], [/203\.0\.113\.7:22/]);
	});

	test('it says that the host is under full control, for how long, and what stays', () => {
		const said = sshEffects({ host_name: 'web-1', minutes: 20 }).map((row) => `${row.headline} ${row.detail}`).join(' | ');
		assert.match(said, /Anything on web-1 can change.*not held back.*Any file, as root.*AI provider.*20 minutes, from when it opens.*What it changed stays/);
		assert.match(sshWho(SHELL as never, { ...answer, projects: [] }).affects, /^web-1\.$/);
	});

	test('a relay that sleeps cannot be approved yet, and links to Google only', () => {
		const html = page({ relay: { ...relay, state: 'asleep' } });
		assert.match(html, /The relay is not connected/);
		assert.match(html, /href="https:\/\/console\.cloud\.google\.com\//);
		assert.match(html, /<button[^>]*disabled[^>]*>\s*(?:<!--[^>]*-->)*\s*Review and approve/);
		assert.equal(parseSessionPage({ ...answer, relay: { ...relay, url: 'https://evil.example/' } }), null);
	});

	test('a blocked request can only be declined', () => {
		const html = page({ blocked: 'the relay does not know this host' });
		assert.match(html, /the relay does not know this host/);
		assert.match(html, /Decline/);
		assert.doesNotMatch(html, /Review and approve/);
	});

	test('open, it is a monitor with End now and nothing to type in', () => {
		const html = page({ state: 'open', opened_at: AT, ends_at: AT });
		assert.match(html, /data-slot="live-output"/);
		assert.match(html, /End now/);
		assert.doesNotMatch(html, /<input|<textarea|Review and approve/);
		const ended = page({ state: 'ended', opened_at: AT, ends_at: AT, ended_at: AT, end_reason: 'lost' });
		assert.match(ended, /The connection to the host was lost/);
		assert.match(ended, /data-slot="live-output"/);
		assert.doesNotMatch(ended, /End now/);
		assert.doesNotMatch(page({ state: 'declined' }), /data-slot="live-output"/);
	});

	test('a reason this console does not know says nothing rather than a code', () => {
		assert.equal(sessionWhy({ state: 'ended', failure: '', end_reason: 'new_word' }), '');
		assert.equal(sessionWhy({ state: 'failed', failure: 'constructor', end_reason: '' }), '');
	});
});

describe('the way to the approval page and back', () => {
	const code = (value: unknown) => Buffer.from(JSON.stringify(value)).toString('base64url');

	test('only the terms and the answer come back', () => {
		const back = { terms: 'Zoë', answer: { id: 'x' } };
		assert.deepEqual(approvalFrom(`#${code({ ...back, more: 1 })}`), back);
		for (const bad of ['', '#', '#section', '#a b', `#${code('x')}`, `#${code({ terms: 1, answer: {} })}`, `#${code({ terms: 'x', answer: [] })}`, `#${'A'.repeat(40_001)}`]) assert.equal(approvalFrom(bad), null, bad.slice(0, 20));
	});

	test('an approval of another session is not sent', () => {
		assert.equal(approvalIsFor(JSON.stringify({ session: SESSION }), SESSION), true);
		for (const terms of [JSON.stringify({ session: HOST }), '{}', 'null', '[]', 'x', '']) assert.equal(approvalIsFor(terms, SESSION), false, terms);
	});

	test('it goes to the approval page and nowhere else', () => {
		const at = 'https://approve.example.com';
		assert.equal(approvalLink({ url: `${at}/#abc` }, at), `${at}/#abc`);
		for (const url of ['https://approve.example.com.evil.example/#a', 'https://evil.example/#a', 'javascript:alert(1)', `${at}@evil.example/#a`, 1]) assert.equal(approvalLink({ url }, at), null, String(url));
	});
});

describe('the monitor reads the API', () => {
	const row = (over: object) => ({ number: 1, command: 'df -h', timeout_seconds: 60, state: 'done', exit_code: 0, stdout: { head: 'a', tail: '', cut: 0 }, stderr: { head: '', tail: '', cut: 0 }, started_at: AT, finished_at: AT, ...over });
	const read = (commands: object[], over: object = {}) => sessionOutput({ ...answer, state: 'open', opened_at: AT, ends_at: AT, commands, ...over }, parseSessionPage).update;

	test('commands become steps; a cut output keeps its two ends and its size', () => {
		const { steps, next, now, ended } = read([row({}), row({ number: 2, state: 'running', exit_code: null, finished_at: null, stdout: { head: 'x', tail: 'z', cut: 9 } })]);
		assert.deepEqual([next, now, ended], [AT, AT, false]);
		assert.deepEqual(steps?.[0], { n: 1, command: 'df -h', state: 'done', exitCode: 0, startedAt: AT, endedAt: AT, output: 'a', errorOutput: null });
		assert.deepEqual([steps?.[1].state, steps?.[1].output], ['running', { head: 'x', tail: 'z', leftOut: 9 }]);
	});

	test('a command that failed, ran out of time or got no answer is never shown as done', () => {
		assert.deepEqual(read([row({ exit_code: 1 }), row({ exit_code: null }), row({ state: 'timeout' }), row({ state: 'stopped' }), row({ state: 'unknown' }), row({ state: 'new' })]).steps?.map((step) => step.state), ['failed', 'failed', 'stopped', 'stopped', 'unknown', 'unknown']);
	});

	test('it goes on while there is more to read, also after the end', () => {
		assert.equal(read([], { state: 'ended', more: true }).ended, false);
		assert.equal(read([], { state: 'ended' }).ended, true);
		assert.throws(() => sessionOutput({ ...answer, commands: [{ number: 1 }] }, parseSessionPage));
	});
});

const access = {
	state: 'on', since: AT, address: '203.0.113.7:22', fingerprint: 'SHA256:abc', relay_address: '198.51.100.7', last_login_at: null, problem: '', removal: '#!/bin/sh\nrm it', relay,
	sessions: [{ ...session, state: 'open', opened_at: AT, ends_at: AT, user_name: 'Ada', client_name: 'Claude' }, { nonsense: true }]
};

describe('SSH access on the host', () => {
	const tab = (over: object = {}) => draw(SshAccessTab, { ssh: parseSshAccess({ ...access, ...over }), hostId: HOST, hostName: 'web-1' }, `/hosts/${HOST}?tab=ssh`);

	test('who can get in, since when, and the sessions', () => {
		const html = tab();
		for (const part of [/SHA256:abc/, /198\.51\.100\.7/, /Never/, /Turn off/, /The disk is full/, /Claude/, /1 /]) assert.match(html, part);
		assert.doesNotMatch(html, /rm it/);
	});

	test('every session that opened has its log, and one that never did has none', () => {
		const logs = (...states: object[]) => tab({ sessions: states.map((over) => ({ ...session, user_name: 'Ada', client_name: 'Claude', ...over })) }).match(/aria-label="Log of the session from /g)?.length ?? 0;
		assert.equal(logs({ state: 'open', opened_at: AT, ends_at: AT }, { state: 'ended', opened_at: AT, ended_at: AT, end_reason: 'asked' }), 2);
		assert.equal(logs({ state: 'pending' }, { state: 'declined' }, { state: 'failed', failure: 'unreachable' }), 0);
	});

	test('the log is read through the host, so that every owner and admin gets it, with whose session it is', async () => {
		const asked: string[] = [];
		const seen: string[] = [];
		const command = { number: 1, command: 'df -h', state: 'running', exit_code: null, stdout: { head: 'a', tail: '', cut: 0 }, stderr: { head: '', tail: '', cut: 0 }, started_at: AT, finished_at: null };
		const payload = { ...session, state: 'open', opened_at: AT, ends_at: AT, user_name: 'Ada', client_name: 'Claude', commands: [command], since: AT, now: AT, more: false };
		const answers = (status: number, body: object) => (async (url: string | URL | Request, init?: RequestInit) => {
			asked.push(`${init?.method ?? 'GET'} ${url}`);
			return Response.json(body, { status });
		}) as typeof fetch;
		const read = (fetchFn: typeof fetch, since: string | null) => readSessionLog(fetchFn, { host_id: HOST, session_id: SESSION }, since, new AbortController().signal, (now) => seen.push(`${now.client_name} ${now.state}`));
		const good = answers(200, { code: 'ok', msg: '', payload });
		const update = await read(good, null);
		await read(good, '2026-12-29T08:00:00+13:00');
		assert.deepEqual([update.steps?.[0].command, update.ended], ['df -h', false]);
		assert.deepEqual(seen, ['Claude open', 'Claude open']);
		assert.deepEqual(asked, [`GET /v1/hosts/${HOST}/ssh-access?session=${SESSION}`, `GET /v1/hosts/${HOST}/ssh-access?session=${SESSION}&since=2026-12-29T08%3A00%3A00%2B13%3A00`]);
		await assert.rejects(read(answers(404, { code: 'not_found', msg: 'not found', payload: null }), null), OutputGone);
	});

	const off = (turn_on: unknown, more: object = {}) => tab({ state: 'off', since: null, sessions: [], turn_on, ...more });
	const may = { allowed: true, blocked: '', approve_at: 'https://approve.example.com' };
	const BUTTON = /<button[^>]*>(?:(?!<\/button>)[\s\S])*Turn on again/;
	const disabled = (html: string) => /\sdisabled(?:[\s=>]|$)/.test(BUTTON.exec(html)?.[0].split('>')[0] ?? '');

	test('off: turn it on again with the passkey, and the block that ends the host’s trust', () => {
		const html = off(may);
		assert.match(html, BUTTON);
		assert.equal(disabled(html), false);
		assert.match(html, /passkey you made for the relay/);
		assert.match(html, /rm it/);
		assert.match(html, /still trusts the key/);
		assert.doesNotMatch(html, /Turn off/);
		assert.match(tab({ state: 'not_set_up', sessions: [] }), /No agent can log in/);
	});

	test('it can’t be turned on: the relay sleeps, the setup differs, the reader may not, the relay is too old', () => {
		const asleep = off({ ...may, blocked: 'the relay sleeps' }, { relay: { ...relay, state: 'asleep' } });
		assert.equal(disabled(asleep), true);
		assert.match(asleep, /The relay is not connected[\s\S]*href="https:\/\/console\.cloud\.google\.com\//);
		assert.doesNotMatch(asleep, /the relay sleeps/);
		const other = off({ ...may, blocked: 'it knows another address' });
		assert.equal(disabled(other), true);
		assert.match(other, /it knows another address/);
		const reader = off({ ...may, allowed: false });
		assert.doesNotMatch(reader, BUTTON);
		assert.match(reader, /Only the owner of this organization/);
		for (const none of [null, undefined, {}, { ...may, approve_at: 'javascript:alert(1)' }]) {
			assert.doesNotMatch(off(none), BUTTON);
			assert.match(off(none), /too old/);
		}
	});

	test('Turn off says what turning it on again takes', () => {
		// The dialog is not drawn while it is closed, so the choice is read from the two texts' rule.
		assert.equal(relayNeedsFile(parseSshAccess({ ...access, relay: { ...relay, can_turn_on: true } })!.relay), false);
		assert.equal(relayNeedsFile(parseSshAccess(access)!.relay), true);
		assert.equal(relayNeedsFile(parseSshAccess({ ...access, relay: { ...relay, state: 'asleep' } })!.relay), false);
	});

	test('an approval that came back is sent only for this host and only for turning it on', () => {
		assert.equal(turnOnIsFor(JSON.stringify({ act: 'turn_on', host_id: HOST }), HOST), true);
		for (const terms of [JSON.stringify({ act: 'turn_on', host_id: SESSION }), JSON.stringify({ host_id: HOST }), JSON.stringify({ act: 'open', host_id: HOST }), 'null', 'x', '']) assert.equal(turnOnIsFor(terms, HOST), false, terms);
	});

	test('an open session shows above every tab with End now', () => {
		assert.match(draw(SshOpenNotice, { ssh: parseSshAccess(access), hostName: 'web-1' }), /“Claude” can run commands as root[\s\S]*End now/);
		assert.doesNotMatch(draw(SshOpenNotice, { ssh: parseSshAccess({ ...access, sessions: [] }), hostName: 'web-1' }), /End now/);
	});

	test('the hosts list takes only a session id', () => {
		const host = { id: HOST, name: 'web-1', status: 'online', node_type: 'server', os: 'debian', arch: 'amd64', enrolled_at: AT, always_on: true };
		const [good, bad] = [parseHost({ ...host, ssh_session: SESSION }), parseHost({ ...host, ssh_session: 'x' })];
		assert.deepEqual([good?.ssh_session, bad?.ssh_session], [SESSION, null]);
	});
});

describe('the relay’s setup', () => {
	const scripts = { server_start: readFileSync(new URL('../../relay/scripts/server-start.sh', import.meta.url), 'utf8'), host_setup: readFileSync(new URL('../../relay/scripts/host-setup.sh', import.meta.url), 'utf8'), host_remove: 'rm it' };
	const held = {
		...relay, id: SESSION, google_project: 'demo-project', server_id: '123456789', service_account: 'relay@demo-project.iam.gserviceaccount.com', key_version: 'projects/demo-project/locations/us/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1',
		ca_key: KEY, fingerprint: 'SHA256:abc', address: '198.51.100.7', set_by: { name: 'Ann', email: 'ann@example.com', owner: true },
		hosts: [
			{ host_id: HOST, name: 'web-1 @SHA256@ $& END_OF_FILE', address: '2001:db8::7', port: 22, host_key: KEY, last_login_at: null, off_at: null, problem: '' },
			{ host_id: SESSION, name: 'off-1', address: '203.0.113.9', port: 2222, host_key: KEY, last_login_at: null, off_at: AT, problem: '' }
		]
	};
	const answer = { relay: held, api: 'https://api.example.com', approve_at: 'https://approve.example.com', scripts, may_set_up: true, off: false };
	const setup = parseRelaySetup(answer);
	const SUM = 'ab'.repeat(32);
	const passkey = { id: 'abc', key: 'A'.repeat(100) };

	test('the relay’s file: every host, also one that is off, and nothing from the page', () => {
		assert.ok(setup?.relay);
		const file = JSON.parse(relayFile(setup.relay, [passkey], setup));
		assert.deepEqual(Object.keys(file), ['api', 'relay_id', 'rp_id', 'origin', 'passkeys', 'ca_key', 'address', 'hosts']);
		assert.deepEqual([file.api, file.rp_id, file.origin, file.ca_key], ['https://api.example.com', 'approve.example.com', 'https://approve.example.com', held.key_version]);
		assert.deepEqual(file.hosts.map((host: { address: string }) => host.address), ['[2001:db8::7]:22', '203.0.113.9:2222']);
	});

	test('the relay connects to the address the API names, never to this page’s', () => {
		for (const api of [undefined, '', 'console.example', "https://a.example';id", 'https://a.example/x', 'https://a.example\n']) assert.equal(parseRelaySetup({ ...answer, api }), null);
		assert.doesNotMatch(readFileSync(new URL('../src/routes/orgs/[id]/relay/RelayFile.svelte', import.meta.url), 'utf8'), /\blocation\b/);
	});

	test('what a save changed, by name', () => {
		assert.ok(setup?.relay);
		const before = setup.relay;
		const [on, off] = before.hosts;
		assert.deepEqual(relayChanges(null, before), []);
		assert.deepEqual(relayChanges(before, before), []);
		const after = { ...before, address: '198.51.100.8', hosts: [{ ...on, port: 23 }, { ...off, off_at: null }] };
		assert.deepEqual(relayChanges(before, after), [{ kind: 'changed', name: '', field: 'address' }, { kind: 'changed', name: on.name }]);
		assert.deepEqual(relayChanges({ ...after, hosts: [after.hosts[0]] }, after), [{ kind: 'added', name: 'off-1' }]);
		assert.deepEqual(relayChanges(after, { ...after, hosts: [after.hosts[0]] }), [{ kind: 'out', name: 'off-1' }]);
		// The page then says what each host needs, with the removal block.
		assert.deepEqual(relayChanges(before, { ...before, ca_key: `${KEY}x` }), [{ kind: 'changed', name: '', field: 'ca_key' }]);
		const page = readFileSync(new URL('../src/routes/orgs/[id]/relay/+page.svelte', import.meta.url), 'utf8');
		assert.match(page, /change\.field === 'ca_key'[\s\S]*\{#if rekeyed \|\| leftOut\.length > 0\}[\s\S]*t\('relay_rekeyed'\)[\s\S]*t\('relay_left_out'[\s\S]{0,200}host_remove/);
	});

	test('the start script takes each value once and as it is', () => {
		assert.ok(setup?.relay);
		const file = relayFile(setup.relay, [passkey], setup);
		const script = startScript(scripts.server_start, ' v0.2.71 ', SUM.toUpperCase(), file);
		assert.ok(script);
		for (const part of [`VERSION='v0.2.71'`, `SHA256='${SUM}'`, `\n${file}\n`]) assert.ok(script.includes(part), part.slice(0, 20));
		assert.equal(script.split('\n').filter((line) => line === 'END_OF_FILE').length, 1);
		for (const [version, sum] of [['', SUM], ["v1.0.0';id;'", SUM], ['v1.0.0', 'x'], ['v1.0.0', `${SUM}'`]]) assert.equal(startScript(scripts.server_start, version, sum, file), null);
	});

	test('the scripts can be read on GitHub at the release that is typed in, and only there', () => {
		assert.equal(scriptSource(' v0.2.74 '), 'https://github.com/more-than-code/bot-control-plane/tree/v0.2.74/relay/scripts');
		for (const bad of ['', 'main', 'v1.0.0/../x', 'v1.0']) assert.equal(scriptSource(bad), null);
	});

	test('nothing but checked values goes into the block that a host runs as root', () => {
		const block = hostBlock(scripts.host_setup, { address: '198.51.100.7', ca_key: `${KEY} a comment` }, HOST);
		assert.ok(block);
		assert.ok(block.includes(`RELAY_ADDRESS='198.51.100.7'\nHOST_ID='${HOST}'\nCA_KEY='${KEY}'\n`));
		assert.doesNotMatch(block, /@[A-Z_]+@/);
		for (const [address, key, id] of [["1.1.1.1';id;'", KEY, HOST], ['198.51.100.7', `${KEY}';id;'`, HOST], ['198.51.100.7', 'ssh-rsa AAAA', HOST], ['198.51.100.7', KEY, "x';id"]]) {
			assert.equal(hostBlock(scripts.host_setup, { address, ca_key: key }, id), null);
		}
	});

	test('passkey entries are read line by line, and a wrong line says so', () => {
		assert.deepEqual(passkeysOf(`${JSON.stringify(passkey)},\n\n${JSON.stringify(passkey)}`), [passkey, passkey]);
		assert.deepEqual(passkeysOf(''), []);
		for (const bad of ['x', '{}', '[]', JSON.stringify({ id: 'a"b', key: passkey.key })]) assert.equal(passkeysOf(bad), null);
	});

	test('a key’s short name is the one that ssh-keygen shows', async () => {
		assert.equal(await fingerprintOf('AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl'), 'SHA256:+DiY3wvvV6TuJJhbpZisF/zLDA0zPMSvHdkr4UvCOqU');
	});

	test('the page: the form with what is held, what to compare, and the removal with its hosts', () => {
		const html = draw(RelayPage, { data: { ...SHELL, owner: true, org: ORG, setup, hosts: [], message: null } }, `/orgs/${ORG.id}/relay`);
		for (const part of [/demo-project/, /Connected/, /SHA256:abc/, /Turn it on again/, /Remove the relay/, /Compare before you use it/, /<dd[^>]*>https:\/\/approve\.example\.com<\/dd>/, /Fill in the release to get the link/]) assert.match(html, part);
		const first = draw(RelayPage, { data: { ...SHELL, owner: true, org: ORG, setup: { ...setup, relay: null }, hosts: [], message: null } }, `/orgs/${ORG.id}/relay`);
		// The organization's tab SSH, open.
		assert.match(html, /aria-current="page"[^>]*>SSH</);
		assert.match(first, /Not set up/);
		assert.match(first, /Set up an SSH relay/);
		assert.doesNotMatch(first, /Remove the relay|Start script/);
	});

	test('what is saved: trimmed, and a port that is no number is refused by the API', () => {
		const fields = { google_project: ' a ', server_id: '1', service_account: 's', key_version: 'v', ca_key: 'k', address: '1.1.1.1' };
		assert.deepEqual(relayBody(fields, [{ host_id: HOST, address: ' 1.1.1.1', port: 'x', host_key: 'k ', turn_on: false }]), { ...fields, google_project: 'a', hosts: [{ host_id: HOST, address: '1.1.1.1', port: 0, host_key: 'k', turn_on: false }] });
	});
});
