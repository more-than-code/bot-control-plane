// One approved command on the server that runs Deploybot itself (api-v1 v1.145, docs/spec-ssh-own-server.md): its page,
// the host's tab and the setup block of that server.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, test } from 'node:test';
import { render } from 'svelte/server';
import { commandEffects } from '../src/lib/approval-pages.ts';
import { COMMAND_TONE, commandIsFor, commandStateText, commandWhy, parseCommandPage, resultText } from '../src/lib/own-command.ts';
import { ownServerBlock, parseRelaySetup, relayFile, settingsFilesOf } from '../src/lib/relay-setup.ts';
import { parseSshAccess } from '../src/lib/ssh-access.ts';
import CommandPage from '../src/routes/host-command/[id]/+page.svelte';
import SshAccessTab from '../src/routes/hosts/[id]/SshAccessTab.svelte';
import SshOpenNotice from '../src/routes/hosts/[id]/SshOpenNotice.svelte';
import { checkCompact, ORG, SHELL } from './harness.ts';
import { setPageUrl } from './stubs/app-state.ts';

const AT = '2026-12-31T08:00:00Z';
const HOST = '22222222-3333-4444-8555-666666666666';
const COMMAND = '77777777-7777-4777-8777-777777777777';
const HASH = 'ab'.repeat(32);
const relay = { state: 'awake', last_seen_at: AT, url: 'https://console.cloud.google.com/compute/instances?project=demo-project' };
const row = {
	request_id: '', command_id: COMMAND, host_id: HOST, host_name: 'syd-1', state: 'pending', failure: '', code: 'ABCD-EFGH', reason: 'See why the disk is full', timeout_seconds: 60, network: false,
	created_at: AT, expires_at: AT, user_name: 'Alex', user_email: 'alex@example.com', client_name: 'Claude', started_at: null, ended_at: null, decided_at: null
};
const answer = {
	...row, org_id: ORG.id, org_name: 'Home Lab', address: '203.0.113.7:22', command: 'df -h\ndu -sh /var/* | sort -h', result: null, output_hash: '', changed: [], delete_at: null, relay, blocked: '',
	client: { name: 'Claude', connected_at: AT, last_used_at: null, new: true }, approve_at: 'https://approve.example.com'
};
const stream = (head: string, tail = '', cut = 0) => ({ head, tail, cut });
const result = { ended: 'exit', exit_code: 1, stdout: stream('first <b>line</b>\n', 'last line\n', 4096), stderr: stream('du: refused\n') };
const held = { state: 'held', started_at: AT, ended_at: AT, delete_at: AT, result, output_hash: HASH };

const draw = (component: unknown, props: object, path = `/host-command/${COMMAND}`) => {
	setPageUrl(`http://console.example${path}`);
	return render(component as never, { props: props as never }).body;
};
const page = (over: object = {}) => {
	const command = parseCommandPage({ ...answer, ...over });
	assert.ok(command);
	return draw(CommandPage, { data: { ...SHELL, view: 'ok', message: null, command } });
};

describe('the command’s page', () => {
	test('it opens compact, with the whole command, its limits and the code', () => {
		checkCompact('command', () => page(), [/High/, /Anything on syd-1 can change/, /This one command, once No internet for it/, /60 seconds at most/, /df -h du -sh \/var\/\* \| sort -h/, /ABCD-EFGH/, /less than a day ago/, /Review and approve/, /Decline/], [/203\.0\.113\.7:22/]);
		assert.match(commandEffects({ host_name: 'syd-1', timeout_seconds: 5, network: true }).map((effect) => `${effect.headline} ${effect.detail}`).join(), /may use the internet.*5 seconds/);
	});

	test('it can’t be approved while the relay sleeps or the API says why not', () => {
		assert.match(page({ relay: { ...relay, state: 'asleep' } }), /<button[^>]*disabled[^>]*>\s*(?:<!--[^>]*-->)*\s*Review and approve/);
		const blocked = page({ blocked: 'The host is offline.' });
		assert.match(blocked, /The host is offline\./);
		assert.doesNotMatch(blocked, /Review and approve/);
	});

	test('the output is shown whole and as text, with what was cut, before Send and Delete', () => {
		const html = page(held);
		assert.match(html, /Ended with exit code 1\.[\s\S]*first &lt;b>line[\s\S]*4096 bytes between[\s\S]*last line[\s\S]*Error output[\s\S]*du: refused[\s\S]*other people's data[\s\S]*Send to agent[\s\S]*Delete output/);
		assert.doesNotMatch(html, /Review and approve|Decline/);
	});

	test('a change to the server’s protection stands above everything else', () => {
		assert.match(page({ ...held, changed: ['/etc/ssh/sshd_config'] }), /role="status"[\s\S]*changed how this server is protected[\s\S]*\/etc\/ssh\/sshd_config[\s\S]*The agent waits[\s\S]*first &lt;b>/);
		assert.doesNotMatch(page(held), /changed how this server/);
	});

	test('an answered command offers nothing more', () => {
		for (const state of ['running', 'sent', 'deleted', 'declined', 'withdrawn', 'expired', 'failed']) {
			const html = page({ state, command: null });
			assert.doesNotMatch(html, /Send to agent|Delete output|Review and approve|Decline</, state);
		}
	});

	test('anything unexpected fails closed', () => {
		const bad = [{ state: 'new' }, { command_id: 'x' }, { approve_at: 'javascript:x' }, { output_hash: 'x' }, { output_hash: HASH }, { ...held, output_hash: '' }, { ...held, result: { ...result, ended: 'x' } }, { ...held, result: { ...result, stdout: 'x' } }, { changed: 'x' }, { timeout_seconds: 0 }, { network: 'no' }, { command: 1 }, { relay: { ...relay, url: 'https://evil.example/' } }];
		for (const over of bad) assert.equal(parseCommandPage({ ...answer, ...over }), null, JSON.stringify(over).slice(0, 80));
	});

	test('an approval that came back is sent only for this command', () => {
		assert.equal(commandIsFor(JSON.stringify({ act: 'command', request: COMMAND }), COMMAND), true);
		for (const terms of [JSON.stringify({ act: 'command', request: HOST }), JSON.stringify({ act: 'open', request: COMMAND }), 'null', 'x', '']) assert.equal(commandIsFor(terms, COMMAND), false, terms);
	});

	test('every state and end has its words', () => {
		for (const state of Object.keys(COMMAND_TONE)) assert.ok(commandStateText(state as never).length > 5, state);
		for (const failure of ['used', 'host_file', 'no_start', 'not_saved', 'busy', 'host_off']) assert.ok(commandWhy({ state: 'failed', failure }), failure);
		assert.equal(commandWhy({ state: 'failed', failure: 'constructor' }), '');
		const ends = (['time', 'stopped', 'unknown'] as const).map((ended) => resultText({ ...result, ended, exit_code: null } as never, 60));
		assert.equal(new Set(ends).size, 3);
	});
});

describe('Deploybot’s own server on the host’s page', () => {
	const access = { state: 'on', since: AT, address: '203.0.113.7:22', fingerprint: 'SHA256:abc', relay_address: '198.51.100.7', last_login_at: AT, relay, problem: '', removal: '', sessions: [], one_command: true, commands: [{ ...row, state: 'held' }, { ...row, state: 'x' }] };

	test('the tab lists its commands, not sessions', () => {
		const ssh = parseSshAccess(access);
		assert.ok(ssh);
		assert.deepEqual([ssh.commands.length, ssh.omitted], [1, 1]);
		const html = draw(SshAccessTab, { hostId: HOST, hostName: 'syd-1', ssh, message: null }, `/hosts/${HOST}?tab=ssh`);
		assert.match(html, /runs Deploybot itself[\s\S]*Waits for you[\s\S]*See why the disk is full/);
		assert.ok(html.includes(`href="/host-command/${COMMAND}"`));
	});

	test('a command that runs or waits shows above every tab', () => {
		const notice = (state: string) => draw(SshOpenNotice, { ssh: parseSshAccess({ ...access, commands: [{ ...row, state }] }), hostName: 'syd-1' });
		assert.match(notice('held'), /waits for you/);
		assert.match(notice('running'), /is running on this server/);
		assert.doesNotMatch(notice('sent'), /host-command/);
	});
});

describe('the setup of Deploybot’s own server', () => {
	const KEY = `ssh-ed25519 ${'A'.repeat(68)}`;
	const script = (name: string) => readFileSync(new URL(`../../relay/scripts/${name}.sh`, import.meta.url), 'utf8');
	const host = { name: 'syd-1', address: '203.0.113.7', port: 22, host_key: KEY, last_login_at: null, off_at: null, problem: '' };
	const setup = parseRelaySetup({
		relay: { ...relay, id: COMMAND, google_project: 'demo-project', server_id: '123456789', service_account: 'relay@demo-project.iam.gserviceaccount.com', key_version: 'projects/demo-project/locations/us/keyRings/r/cryptoKeys/k/cryptoKeyVersions/1', ca_key: KEY, fingerprint: 'SHA256:abc', address: '198.51.100.7', set_by: { name: 'Ann', email: 'ann@example.com', owner: true }, hosts: [{ ...host, host_id: HOST }, { ...host, host_id: COMMAND, name: 'web-1' }] },
		api: 'https://api.example.com', approve_at: 'https://approve.example.com', server_host_id: HOST,
		scripts: { server_start: 'x', host_setup: 'x', host_remove: 'x', own_server_setup: script('own-server-setup'), own_server_remove: script('own-server-remove') }
	});
	const passkey = { id: 'abc', key: 'A'.repeat(100) };
	const files = ['/etc/deploybot/api.env', '/opt/other/.env'];

	test('the relay’s file allows it single commands only', () => {
		assert.ok(setup?.relay);
		assert.deepEqual(JSON.parse(relayFile(setup.relay, [passkey], setup)).hosts.map((entry: { only?: string }) => entry.only), ['command', undefined]);
	});

	test('its block takes each checked value once', () => {
		assert.ok(setup);
		const block = ownServerBlock(setup, [passkey], files, ' v0.2.80 ', HASH.toUpperCase());
		assert.ok(block);
		for (const part of [`RELAY_ADDRESS='198.51.100.7'`, `HOST_ID='${HOST}'`, `CA_KEY='${KEY}'`, `VERSION='v0.2.80'`, `SHA256='${HASH}'`]) assert.ok(block.includes(part), part);
		assert.doesNotMatch(block, /@[A-Z_0-9]+@/);
		const own = JSON.parse(block.slice(block.indexOf('END_OF_FILE\'\n') + 13, block.indexOf('\nEND_OF_FILE\n')));
		assert.deepEqual(own, { host_id: HOST, rp_id: 'approve.example.com', origin: 'https://approve.example.com', passkeys: [passkey], settings_files: files });
		for (const missing of [ownServerBlock(setup, [], files, 'v0.2.80', HASH), ownServerBlock(setup, [passkey], [], 'v0.2.80', HASH), ownServerBlock(setup, [passkey], null, 'v0.2.80', HASH), ownServerBlock(setup, [passkey], files, "v1.0.0'", HASH), ownServerBlock(setup, [passkey], files, 'v0.2.80', 'x'), ownServerBlock({ ...setup, server_host_id: null }, [passkey], files, 'v0.2.80', HASH)]) assert.equal(missing, null);
	});

	test('settings files are full, plain paths', () => {
		assert.deepEqual(settingsFilesOf(` ${files[0]} \n\n${files[1]}`), files);
		for (const bad of ['api.env', '/etc/../x', '/etc//x', '/etc/', '/a b', "/a';id;'", '/a/./b']) assert.equal(settingsFilesOf(bad), null, bad);
	});
});
